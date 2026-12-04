import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, episodeCode, img, saveProgress, type Episode, type Title } from "../api";
import { iosApp, nativeBest, nativePlayer, type NativeResult } from "../device";
import { currentLang, errorText, t } from "../i18n";
import { useHLS, needsHLS } from "../hls";
import { capsParam, hevcParam } from "../hevc";
import { Icon } from "../icons";
import { playPath } from "../paths";
import { useProfile } from "../profile";
import { resumeAt } from "../progress";
import { navigate } from "../router";
import {
  isTextSubtitle,
  newSubtitleSession,
  pickAudio,
  preferredAudioLang,
  preferredSubtitleLang,
  pickSubtitle,
  setPreferredAudioLang,
  setPreferredSubtitle,
  subtitleLabel,
  trackLabel,
  type Track,
} from "../tracks";
import { useTech } from "./TechInfo";

/** Playback speeds of the panel (mockup « Lecteur Kinoria »). */
const SPEEDS = [0.75, 1, 1.25, 1.5, 2];

interface PlayInfo {
  mode: "direct" | "remux" | "transcode";
  container: string;
  duration: number;
  title: Title;
  episode?: Episode;
  next?: Episode | null;
  tracks?: Track[];
  resolution?: string;
  hdr?: string;
  /** HDR the GPU failed to convert during a previous conversion: washed-out colours. */
  tonemapOff?: boolean;
  /** Frame rate from the technical details (0: unknown), for the native players' display rate matching. */
  frameRate?: number;
}

const fmt = (s: number) => {
  if (!isFinite(s) || s < 0) s = 0;
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = Math.floor(s % 60);
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${String(sec).padStart(2, "0")}` : `${m}:${String(sec).padStart(2, "0")}`;
};

/** Explains a playback error: briefly requests the stream again to read the server's message. */
async function explain(url: string, mediaError: MediaError | null): Promise<string> {
  const ac = new AbortController();
  try {
    const r = await fetch(url, { signal: ac.signal, headers: { Range: "bytes=0-0" } });
    if (!r.ok) return (await r.text()).trim() || t("Erreur du serveur (HTTP {status}).", { status: r.status });
  } catch {
    return t("Le serveur ne répond pas.");
  } finally {
    ac.abort();
  }
  if (mediaError?.code === MediaError.MEDIA_ERR_SRC_NOT_SUPPORTED || mediaError?.code === MediaError.MEDIA_ERR_DECODE) {
    return t("Ce navigateur ne sait pas lire la vidéo de ce fichier (souvent du HEVC/H.265). Essayez Safari, Edge ou Chrome sous Windows.");
  }
  return t("La lecture s'est interrompue.");
}

/** Full-screen player for a movie, or for a series episode when episode (id at the source) is given. */
export function Player({ id, episode, onExit }: { id: number; episode?: number; onExit: () => void }) {
  const base = episode ? `/api/titles/${id}/episodes/${episode}` : `/api/titles/${id}`;
  // Version chosen on the movie page (?source=), passed on every call; otherwise the server picks the default one.
  // Series: version chosen for the whole series, the episode is played from that release.
  const source = new URLSearchParams(window.location.search).get("source") ?? "";
  // Native player: default version = the best (4K, Dolby Vision), which the TV decodes itself.
  const best = !source && !!nativePlayer();
  const caps = !source && !best ? capsParam() : "";
  const hevc = [hevcParam(), source ? `source=${source}` : "", best ? nativeBest() : "", caps].filter(Boolean).join("&");
  const video = useRef<HTMLVideoElement>(null);
  const wrap = useRef<HTMLDivElement>(null);
  const [info, setInfo] = useState<PlayInfo | null>(null);
  const [error, setError] = useState<string>();
  const [offset, setOffset] = useState(0);
  const [time, setTime] = useState(0);
  const [duration, setDuration] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [waiting, setWaiting] = useState(true);
  // Autoplay refused by the browser (iPhone, iPad: video with sound started without a recent tap).
  const [blocked, setBlocked] = useState(false);
  const [muted, setMuted] = useState(false);
  const [ui, setUi] = useState(true);
  const hideTimer = useRef<number>(undefined);
  const [tracks, setTracks] = useState<Track[]>([]);
  const [audio, setAudio] = useState(0);
  // Subtitles: chosen track (-1: none) and current stream extraction session (empty: no extraction).
  const [sub, setSub] = useState(-1);
  const [sid, setSid] = useState("");
  // TV application in the background: stream cut (provider connection released), resumed on return.
  const [suspended, setSuspended] = useState(false);
  const [reload, setReload] = useState(0);
  const [menu, setMenu] = useState(false);
  // Playback speed: kept for this playback (a new stream, after a seek or a track change, starts at it again).
  const [rate, setRate] = useState(1);
  const menuOpen = useRef(false);
  menuOpen.current = menu;
  const techState = useTech(id, !episode, [source ? `source=${source}` : "", best ? nativeBest() : "", caps].filter(Boolean).join("&"));
  const tech = techState === "error" ? null : techState;
  const pid = useProfile()?.id ?? 0;
  // Start position: forced ?t= ("Start over": t=0), otherwise the profile's saved position.
  const startParam = new URLSearchParams(window.location.search).get("t");
  const [resume, setResume] = useState<number>();
  const [ready, setReady] = useState(false);
  const pendingSeek = useRef(0);
  const started = useRef(false);

  useEffect(() => {
    if (startParam !== null) return setResume(Math.max(0, Number(startParam) || 0));
    if (!pid) return setResume(0);
    const ac = new AbortController();
    const key = episode ? String(episode) : "";
    api
      .progress(pid, id, ac.signal)
      .then((rows) => setResume(resumeAt(rows.find((r) => (r.episode ?? "") === key))))
      .catch(() => !ac.signal.aborted && setResume(0));
    return () => ac.abort();
  }, [pid, id, episode, startParam]);

  useEffect(() => {
    const ac = new AbortController();
    fetch(`${base}/play${hevc ? `?${hevc}` : ""}`, { signal: ac.signal })
      .then(async (r) => {
        if (!r.ok) throw new Error((await r.text()).trim() || `HTTP ${r.status}`);
        return r.json() as Promise<PlayInfo>;
      })
      .then((i) => {
        setInfo(i);
        setDuration(i.duration || 0);
        // Tracks already known (file already converted): start directly with the preferred language.
        setTracks(i.tracks ?? []);
        setAudio(pickAudio(i.tracks ?? []));
        document.title = `${i.title.name}${i.episode ? ` ${episodeCode(i.episode)}` : ""} – Kinoria`;
      })
      .catch((e) => !ac.signal.aborted && setError(errorText(e)));
    return () => {
      ac.abort();
      document.title = "Kinoria";
    };
  }, [base, hevc]);

  // Starting at the resume position: the converted stream starts right there; a file played as is
  // is seeked there as soon as its metadata is loaded.
  useEffect(() => {
    if (!info || resume === undefined || ready) return;
    if (info.mode === "remux" || info.mode === "transcode") {
      setOffset(resume);
      // Tracks already known: text subtitles are extracted from the start, so they can be shown without a restart.
      if ((info.tracks ?? []).some(isTextSubtitle)) {
        setSid(newSubtitleSession());
        setSub(pickSubtitle(info.tracks ?? []));
      }
    } else pendingSeek.current = resume;
    setReady(true);
  }, [info, resume, ready]);

  const next = info?.next;
  const playNext = useCallback(() => next && navigate(playPath(id, next.id, Number(source) || undefined), { replace: true }), [id, next, source]);

  // Remux and transcoding produce a stream without an index: a seek restarts the conversion from the wanted position.
  const remux = info?.mode === "remux" || info?.mode === "transcode";
  const textSubs = tracks.filter(isTextSubtitle);
  const hasSubs = remux && textSubs.length > 0;
  // Image subtitles (PGS, VobSub): the browser can't display them; flagged in the menu rather than hidden.
  const imageSubs = tracks.filter((t) => t.kind === "subtitle" && !isTextSubtitle(t));
  // A conversion started past 0 begins on the keyframe before that position (video copied): the server tells where,
  // under this token, and the displayed position is corrected (ticket #157: it was ahead by up to one GOP).
  const seekToken = useMemo(
    () => (remux && offset > 0 ? Array.from(crypto.getRandomValues(new Uint8Array(8)), (b) => b.toString(16).padStart(2, "0")).join("") : ""),
    // A new token for every new stream: position, track, subtitles session or reload.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [remux, offset, audio, sid, reload],
  );
  const [startFix, setStartFix] = useState(0);
  useEffect(() => setStartFix(0), [seekToken]);
  const query = [hevc, remux && offset > 0 ? `start=${offset.toFixed(1)}` : "", seekToken ? `seek=${seekToken}` : "", remux && audio > 0 ? `audio=${audio}` : "", remux && sid ? `sid=${sid}` : ""]
    .filter(Boolean)
    .join("&");
  // TV application: playback is handed to the native player (original file), the page plays nothing itself.
  const native = nativePlayer();
  const src = info && ready && !native ? `${base}/stream${query ? `?${query}` : ""}` : undefined;
  // Safari, iPhone, iPad: conversions go through an HLS session (see hls.ts).
  const viaHLS = remux && needsHLS();
  const hls = useHLS(src, viaHLS, reload);
  useEffect(() => {
    if (hls.error) setError(hls.error);
  }, [hls.error]);

  const nativeStarted = useRef(false);
  useEffect(() => {
    if (!native || !info || resume === undefined || nativeStarted.current) return;
    nativeStarted.current = true;
    const q = [source ? `source=${source}` : "", best ? nativeBest() : "", "direct=1"].filter(Boolean).join("&");
    // iOS application: its player (VLC) doesn't send the session cookie, it gets a playback token.
    const token = iosApp
      ? fetch(`/api/play-token?path=${encodeURIComponent(`${base}/stream`)}`)
          .then((r) => (r.ok ? (r.json() as Promise<{ token: string }>) : { token: "" }))
          .then((r) => (r.token ? `&t=${r.token}` : ""))
          .catch(() => "")
      : Promise.resolve("");
    void token.then((t) =>
    native.play(
      JSON.stringify({
        url: `${location.origin}${base}/stream?${q}${t}`,
        title: info.title.name,
        subtitle: info.episode ? `${episodeCode(info.episode)}${info.episode.name ? ` · ${info.episode.name}` : ""}` : "",
        quality: [info.resolution || tech?.resolution, info.hdr || tech?.hdr].filter(Boolean).join(" · "),
        startMs: Math.round(resume * 1000),
        durationMs: Math.round((info.duration || 0) * 1000),
        progressUrl: pid ? `${location.origin}/api/profiles/${pid}/progress/${id}` : "",
        episode: episode ?? 0,
        audioLang: preferredAudioLang() ?? "",
        subtitleLang: preferredSubtitleLang() ?? "",
        lang: currentLang(),
        // Next episode: button in the native players' bar.
        frameRate: info.frameRate ?? 0,
        nextTitle: info.next ? `${episodeCode(info.next)}${info.next.name ? ` · ${info.next.name}` : ""}` : "",
      }),
    ),
    );
  }, [native, info, resume, base, source, best, pid, id, episode, reload]);

  // Back from the native player: next episode at the end of an episode, message on error, otherwise back to the page.
  const nativeDone = useRef<(r: NativeResult) => void>(() => {});
  nativeDone.current = (r: NativeResult) => {
    if (r.error) setError(r.error);
    else if ((r.ended || r.next) && next) playNext();
    else onExit();
  };
  useEffect(() => {
    if (!native) return;
    const w = window as unknown as { kinoriaPlayerDone?: (json: string) => void };
    w.kinoriaPlayerDone = (json: string) => {
      try {
        nativeDone.current(JSON.parse(json) as NativeResult);
      } catch {
        nativeDone.current({});
      }
    };
    return () => {
      delete w.kinoriaPlayerDone;
    };
  }, [native]);
  const current = remux ? offset + startFix + time : time;

  // Real start of the conversion (see seekToken): asked once playback begins, ffmpeg has muxed its first packets by
  // then. A few tries, the answer can lag slightly behind the first bytes.
  const fixedFor = useRef("");
  const fixStart = () => {
    const token = seekToken;
    if (!token || fixedFor.current === token) return;
    fixedFor.current = token;
    const want = offset;
    let tries = 0;
    const ask = () =>
      void fetch(`/api/seek-start?token=${token}`)
        .then((r) => (r.ok ? (r.json() as Promise<{ start: number }>) : Promise.reject(new Error(String(r.status)))))
        .then((r) => {
          const fix = r.start - want;
          if (fix <= 0 && fix > -60) setStartFix(fix);
        })
        .catch(() => {
          if (++tries < 5) window.setTimeout(ask, 600);
        });
    ask();
  };

  const seek = useCallback(
    (t: number) => {
      const v = video.current;
      if (!v) return;
      const total = duration || tech?.duration || (remux ? 0 : v.duration) || 0;
      t = Math.max(0, total ? Math.min(t, total - 1) : t);
      if (remux) {
        // Cut the old stream right away: otherwise the browser keeps it open for several seconds
        // and the seek briefly uses a second provider connection.
        v.pause();
        v.removeAttribute("src");
        v.load();
        setTime(0);
        setOffset(t);
        // New stream: new subtitle session (cue times counted from the seek).
        if (hasSubs) setSid(newSubtitleSession());
      } else {
        v.currentTime = t;
      }
    },
    [duration, remux, tech?.duration, hasSubs],
  );

  // Tracks discovered during the first conversion: preferred audio language different from the first track, or
  // subtitles in the usual language, restart at the current position with the right settings.
  const discoverRef = useRef<(t: Track[]) => void>(() => {});
  discoverRef.current = (t: Track[]) => {
    const wantAudio = pickAudio(t);
    const wantSub = pickSubtitle(t, wantAudio);
    if (wantAudio === audio && wantSub < 0) return;
    setAudio(wantAudio);
    setSub(wantSub);
    if (wantSub >= 0) setSid(newSubtitleSession());
    setTime(0);
    setOffset(current);
  };

  // First conversion of this file: ffmpeg describes its tracks and duration at startup, fetch them a few
  // seconds later (the duration is used when the source doesn't declare it).
  const audioTracks = tracks.filter((t) => t.kind === "audio");
  // Audio processing: announced by the HLS session (Safari, iOS), otherwise deduced from the selected track (the server
  // converts multichannel audio to AAC 5.1 for other browsers).
  const listened = audioTracks.find((t) => t.index === audio);
  const soundOut = hls.audio ?? (listened?.channels && !/^(mono|stereo|[12] channels?)$/.test(listened.channels) ? "aac51" : "aac");
  const known = tracks.length > 0 && duration > 0;
  useEffect(() => {
    if (!remux || known || playing === false) return;
    const ac = new AbortController();
    let tries = 0;
    const timer = window.setInterval(() => {
      if (++tries > 5) return window.clearInterval(timer); // i18n-ignore
      fetch(`${base}/tracks${source ? `?source=${source}` : ""}`, { signal: ac.signal })
        .then(async (r) => {
          if (!r.ok) return;
          const d = Number(r.headers.get("X-Duration") ?? 0);
          if (d > 0) setDuration((cur) => cur || d);
          const t = (await r.json()) as Track[];
          if (!t.length) return;
          window.clearInterval(timer);
          setTracks(t);
          discoverRef.current(t);
        })
        .catch(() => {});
    }, 2500);
    return () => {
      ac.abort();
      window.clearInterval(timer);
    };
  }, [remux, known, playing, base, audio, source]);

  // Switching track restarts the conversion at the current position (the converted stream holds only one track).
  const changeAudio = useCallback(
    (index: number, remember = true) => {
      if (remember) setPreferredAudioLang(tracks.find((t) => t.kind === "audio" && t.index === index)?.lang);
      setMenu(false);
      if (index === audio) return;
      setAudio(index);
      setTime(0);
      setOffset(current);
      if (hasSubs) setSid(newSubtitleSession());
    },
    [tracks, audio, current, hasSubs],
  );

  // Choosing subtitles: if the current stream doesn't extract any (tracks discovered during playback), it is
  // restarted at the current position with an extraction session.
  const changeSub = (index: number) => {
    setMenu(false);
    setPreferredSubtitle(index < 0 ? "off" : (tracks.find((t) => t.kind === "subtitle" && t.index === index)?.lang ?? "off"));
    setSub(index);
    if (index >= 0 && !sid && remux) { // i18n-ignore
      setSid(newSubtitleSession());
      setTime(0);
      setOffset(current);
    }
  };

  // Cues extracted by the server, added as the conversion goes to a text track of the video.
  // Their times start at the beginning of the converted stream, like currentTime.
  useEffect(() => {
    const v = video.current;
    if (!v || !sid || sub < 0 || !src) return;
    const tt = v.addTextTrack("subtitles", t("Sous-titres"));
    tt.mode = "showing";
    let from = 0;
    let done = false;
    const ac = new AbortController();
    const tick = async () => {
      if (done) return;
      try {
        const r = await fetch(`${base}/subtitles?sid=${sid}&track=${sub}&from=${from}`, { signal: ac.signal });
        if (!r.ok) return;
        const d = (await r.json()) as { cues: { start: number; end: number; text: string }[]; next: number; done: boolean };
        for (const c of d.cues) {
          const cue = new VTTCue(c.start, c.end, c.text);
          // Above the player controls (and their gradient), as a percentage of the picture height.
          cue.snapToLines = false;
          cue.line = 80;
          tt.addCue(cue);
        }
        from = d.next;
        done = d.done;
      } catch {
        /* next attempt on the next round */
      }
    };
    void tick();
    const timer = window.setInterval(tick, 3000);
    return () => {
      ac.abort();
      window.clearInterval(timer);
      tt.mode = "disabled";
    };
  }, [src, sid, sub, base]);

  const toggle = useCallback(() => {
    const v = video.current;
    if (!v) return;
    if (v.paused) void v.play();
    else v.pause();
  }, []);

  const fullscreen = useCallback(() => {
    if (document.fullscreenElement) void document.exitFullscreen();
    else void wrap.current?.requestFullscreen();
  }, []);

  const poke = useCallback(() => {
    setUi(true);
    clearTimeout(hideTimer.current);
    // Controls stay visible while the audio menu is open.
    hideTimer.current = window.setTimeout(
      () => {
        if (video.current?.paused || menuOpen.current) return;
        setUi(false);
        // Controls hidden: no button selected any more, arrows go back to seeking forward and back.
        if ((document.activeElement as HTMLElement | null)?.closest(".player-controls")) (document.activeElement as HTMLElement).blur();
      },
      4000, // mockup: the controls hide after 4 s of playback (ticket #160)
    );
  }, []);

  // Touch screens (mockup, « Lecteur Kinoria »): a tap shows or hides the controls instead of pausing, a double tap on
  // either side moves 10 s back or forward, like the native players (ticket #159).
  const coarse = useMemo(() => typeof matchMedia === "function" && matchMedia("(pointer: coarse)").matches, []);
  const tapTimer = useRef<number | undefined>(undefined);
  const onVideoTap = (e: React.MouseEvent<HTMLVideoElement>) => {
    if (!coarse) {
      toggle();
      return;
    }
    e.stopPropagation(); // the player's own click shows the controls
    const x = e.clientX / window.innerWidth;
    if (tapTimer.current !== undefined) {
      window.clearTimeout(tapTimer.current);
      tapTimer.current = undefined;
      if (x < 0.4) seek(current - 10);
      else if (x > 0.6) seek(current + 10);
      poke();
      return;
    }
    tapTimer.current = window.setTimeout(() => {
      tapTimer.current = undefined;
      if (ui && !video.current?.paused) setUi(false);
      else poke();
    }, 280);
  };
  useEffect(() => () => window.clearTimeout(tapTimer.current), []);

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.altKey || e.ctrlKey || e.metaKey) return;
      // A control button is selected (remote): arrows and OK belong to it (see nav.ts). The panel, the error box and the
      // top bar too: OK there paused the film instead of choosing (audit of 3 December 2026).
      const onControl = !!(document.activeElement as HTMLElement | null)?.closest(
        ".player-controls, .player-panel, .player-error, .player-top, .player-start",
      );
      switch (e.key) {
        case " ":
        case "Enter":
          if (onControl) break;
          e.preventDefault();
          toggle();
          break;
        case "k":
          e.preventDefault();
          toggle();
          break;
        case "ArrowRight":
          if (!onControl) seek(current + 10);
          break;
        case "ArrowLeft":
          if (!onControl) seek(current - 10);
          break;
        case "ArrowUp":
        case "ArrowDown":
          break;
        case "l":
          seek(current + 10);
          break;
        case "j":
          seek(current - 10);
          break;
        case "f":
          fullscreen();
          break;
        case "m":
          setMuted((m) => !m);
          break;
        case "Escape":
          if (menuOpen.current) setMenu(false);
          else if (!document.fullscreenElement) onExit();
          break;
        default:
          return;
      }
      poke();
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [toggle, seek, fullscreen, poke, onExit, current]);

  useEffect(() => {
    if (video.current) video.current.muted = muted;
  }, [muted]);

  useEffect(() => () => clearTimeout(hideTimer.current), []);

  // Menu open: focus on the active item; closed while we were in it (remote): back to its button.
  const menuWasOpen = useRef(false);
  useEffect(() => {
    if (menu) {
      const el =
        document.querySelector<HTMLElement>(".player-panel .player-panel-item.active") ??
        document.querySelector<HTMLElement>(".player-panel .player-panel-item");
      el?.focus();
    } else if (menuWasOpen.current && (!document.activeElement || document.activeElement === document.body)) {
      document.querySelector<HTMLElement>(".player-chip[aria-expanded]")?.focus();
    }
    menuWasOpen.current = menu;
  }, [menu]);

  useEffect(() => {
    const back = (e: Event) => {
      if (!menuOpen.current) return;
      e.preventDefault();
      setMenu(false);
    };
    window.addEventListener("kinoria-back", back);
    return () => window.removeEventListener("kinoria-back", back);
  }, []);

  // When the player closes (back, next episode), cut the stream right away: once removed from the page,
  // the video element would keep its connection open for several seconds and hold a provider connection.
  useEffect(() => {
    const v = video.current;
    return () => {
      if (!v) return;
      v.pause();
      v.removeAttribute("src");
      v.load();
    };
  }, [src]);

  const onError = async () => {
    if (!src) return;
    setError(await explain(src, video.current?.error ?? null));
  };

  // While converting, video.duration only reflects what has been received so far: prefer the catalogue duration, then the technical info's.
  const total = duration || tech?.duration || (remux ? 0 : (video.current?.duration ?? 0));
  const pct = total ? Math.min(100, (current / total) * 100) : 0;
  const movie = info?.title;


  // Saving the position (resume playback): every 15 s during playback, on pause, at the end and when
  // leaving the player. Nothing is sent until the video has started.
  const saveRef = useRef<(keepalive?: boolean) => void>(() => {});
  saveRef.current = (keepalive = false) => {
    if (!pid || !info || !started.current) return;
    saveProgress(pid, id, { episode, position: current, duration: total }, keepalive);
  };
  // Kinoria TV in the background (Home key): save the position and cut the stream; on return, playback
  // resumes from the same place (new conversion, or seeking a file played as is).
  const suspendedAt = useRef(0);
  const resumeRef = useRef<() => void>(() => {});
  resumeRef.current = () => {
    if (!suspended) return;
    setSuspended(false);
    const at = suspendedAt.current;
    if (remux) {
      setTime(0);
      setOffset(at);
      if (hasSubs) setSid(newSubtitleSession());
    } else {
      pendingSeek.current = at;
    }
    setReload((n) => n + 1);
  };
  const positionRef = useRef(0);
  positionRef.current = current;
  // Retry after an error: same position, stream reopened (new conversion if needed).
  const retry = () => {
    const at = positionRef.current;
    setError(undefined);
    // Native player (TV, iPhone): restart it with the same version.
    if (native) nativeStarted.current = false;
    if (remux) {
      setTime(0);
      setOffset(at);
      if (hasSubs) setSid(newSubtitleSession());
    } else {
      pendingSeek.current = at;
    }
    setReload((n) => n + 1);
  };
  useEffect(() => {
    const hide = () => {
      const v = video.current;
      if (!v || !src) return;
      suspendedAt.current = positionRef.current;
      saveRef.current(true);
      v.pause();
      v.removeAttribute("src");
      v.load();
      setSuspended(true);
    };
    const show = () => resumeRef.current();
    window.addEventListener("kinoria-hide", hide);
    window.addEventListener("kinoria-show", show);
    return () => {
      window.removeEventListener("kinoria-hide", hide);
      window.removeEventListener("kinoria-show", show);
    };
  }, [src]);

  useEffect(() => {
    if (!playing) return;
    const timer = window.setInterval(() => saveRef.current(), 15000);
    return () => window.clearInterval(timer);
  }, [playing]);
  useEffect(() => {
    // Tab closed, page reloaded or navigating to another page: the component is not unmounted.
    const leave = () => saveRef.current(true);
    window.addEventListener("pagehide", leave);
    return () => {
      window.removeEventListener("pagehide", leave);
      leave();
    };
  }, []);

  // Version played (mockup « Lecteur Kinoria »): quality pills in the top bar, and how the browser gets it, in words.
  const pills = info ? [info.resolution || tech?.resolution, info.hdr || tech?.hdr].filter((q): q is string => !!q) : [];
  const formatTitle = !info
    ? ""
    : info.mode === "transcode"
      ? info.tonemapOff
        ? t("Image réencodée en H.264 par le GPU du serveur, mais le HDR n'a pas pu être converti : couleurs délavées. Une version H.264 ou un appareil qui lit le HEVC donnera une image juste.")
        : t("Image réencodée en H.264 par le GPU du serveur (ce navigateur ne lit pas le HEVC), HDR converti en SDR")
      : remux
        ? soundOut === "copy"
          ? t("Image et son d'origine recopiés sans perte ; seul le conteneur change (segments HLS)")
          : soundOut === "surround"
            ? t("Image d'origine recopiée sans perte ; son multicanal converti en Dolby Digital Plus 5.1")
            : soundOut === "aac51"
              ? t("Image d'origine recopiée sans perte ; son multicanal converti en AAC 5.1 et le fichier remis au format MP4")
              : t("Image d'origine recopiée sans perte ; seul le son est converti (stéréo AAC) et le fichier remis au format MP4")
        : t("Fichier lu tel quel par le navigateur");
  const formatText = !info
    ? ""
    : info.mode === "transcode"
      ? info.tonemapOff
        ? t("transcodage · HDR non converti")
        : t("transcodage")
      : remux
        ? soundOut === "copy"
          ? t("vidéo et son d'origine")
          : soundOut === "surround" || soundOut === "aac51"
            ? t("vidéo d'origine · son 5.1 converti")
            : t("vidéo d'origine · son converti")
        : t("lecture directe");
  // Menu button: language and format of the audio being played (« FRANÇAIS · E-AC3 5.1 »).
  const audioLabel = listened ? trackLabel(listened) : t("Audio et sous-titres");

  return (
    <div ref={wrap} className={`player${ui ? "" : " hide-ui"}`} onMouseMove={poke} onClick={poke} data-nav-seek>
      {movie?.backdrop && waiting && !error && <img className="player-backdrop" src={img(movie.backdrop, "w1280")} alt="" />}
      {src && hls.url && !error && (
        <video
          key={`${src}#${reload}`}
          ref={video}
          src={hls.url}
          autoPlay
          playsInline
          onClick={onVideoTap}
          onDoubleClick={coarse ? undefined : fullscreen}
          onPlay={() => {
            setPlaying(true);
            setBlocked(false);
          }}
          onPause={() => {
            setPlaying(false);
            setUi(true);
            saveRef.current();
          }}
          onWaiting={() => setWaiting(true)}
          onPlaying={() => {
            started.current = true;
            fixStart();
            setWaiting(false);
          }}
          // Re-rendered once per displayed second instead of four times a second (ticket #158: the whole player was
          // redrawn on every timeupdate); the position used by seeks and saves lags by less than a second.
          onTimeUpdate={(e) => {
            const t = e.currentTarget.currentTime;
            setTime((prev) => (Math.floor(prev) === Math.floor(t) ? prev : t));
          }}
          onLoadedMetadata={(e) => {
            const v = e.currentTarget;
            v.defaultPlaybackRate = rate;
            v.playbackRate = rate;
            v.play().catch((err: unknown) => {
              if (err instanceof DOMException && err.name === "NotAllowedError") {
                setBlocked(true);
                setWaiting(false);
              }
            });
            if (!remux && isFinite(v.duration)) setDuration(v.duration);
            // HLS of an ongoing conversion: the playlist grows, some players start near its end as for
            // a live stream. The stream starts at the requested position: go back to its beginning.
            if (viaHLS && v.currentTime > 0.5 && v.seekable.length > 0) v.currentTime = v.seekable.start(0);
            if (pendingSeek.current > 0) {
              v.currentTime = pendingSeek.current;
              pendingSeek.current = 0;
            }
          }}
          onError={onError}
          onEnded={() => {
            // Position actually reached, not the duration: a stream cut before the end doesn't mark the title as watched.
            saveRef.current();
            // Ended well before the expected duration: stream cut (playback stopped by the administrator, failure). Explain it
            // instead of leaving or moving to the next episode.
            if (src && total > 0 && current < total - 90) {
              void explain(src, null).then(setError);
              return;
            }
            if (next) playNext();
            else onExit();
          }}
        />
      )}

      <div className="player-top">
        <button className="player-btn" onClick={onExit} aria-label={t("Retour")}>
          <Icon name="left" size={30} />
        </button>
        {movie && (
          <div className="player-titles">
            <span className="player-title">{movie.name}</span>
            {info?.episode && (
              <span className="player-episode">
                {episodeCode(info.episode)}
                {info.episode.name ? ` · ${info.episode.name}` : ""}
              </span>
            )}
            {info && (
              <span className="player-format" title={formatTitle}>
                {info.container.toUpperCase()} · {formatText}
              </span>
            )}
          </div>
        )}
        {pills.length > 0 && (
          <div className="player-pills">
            {pills.map((q) => (
              <span key={q} className={`badge-q${/vision|^dv$/i.test(q) ? " q-dv" : /hdr|hlg/i.test(q) ? " q-hdr" : ""}`}>
                {q}
              </span>
            ))}
          </div>
        )}
      </div>

      {(waiting || !info) && !error && !blocked && <div className="player-spinner" role="status" aria-label={t("Chargement")} />}
      {blocked && !error && (
        <button className="player-start" data-nav-item onClick={() => void video.current?.play()} aria-label={t("Lancer la lecture")}>
          <Icon name="play" size={44} />
        </button>
      )}

      {error && (
        <div className="player-error" role="alert" data-nav-row>
          <p>{error}</p>
          <div className="player-error-actions">
            <button className="btn btn-play" onClick={retry} autoFocus data-nav-item>
              {t("Réessayer")}
            </button>
            <button className="btn btn-more" onClick={onExit} data-nav-item>
              {t("Retour")}
            </button>
          </div>
        </div>
      )}

      {info && !error && !native && (
        <div className="player-bottom">
          <div
            className="player-progress"
            role="slider"
            tabIndex={0}
            aria-label={t("Position")}
            aria-valuemin={0}
            aria-valuemax={Math.round(total)}
            aria-valuenow={Math.round(current)}
            aria-valuetext={t("{current} sur {total}", { current: fmt(current), total: fmt(total) })}
            onKeyDown={(e) => {
              // Keyboard: arrows ±10 s, Page Up / Page Down ±1 min, Home / End.
              const step = { ArrowLeft: -10, ArrowRight: 10, ArrowDown: -10, ArrowUp: 10, PageDown: -60, PageUp: 60 }[e.key];
              let to: number | undefined = step !== undefined ? current + step : undefined;
              if (e.key === "Home") to = 0;
              if (e.key === "End" && total) to = total - 1;
              if (to === undefined) return;
              e.preventDefault();
              e.stopPropagation();
              seek(to);
            }}
            onClick={(e) => {
              if (!total) return;
              const r = e.currentTarget.getBoundingClientRect();
              seek(((e.clientX - r.left) / r.width) * total);
            }}
          >
            <div className="player-progress-fill" style={{ width: `${pct}%` }} />
            <div className="player-progress-knob" style={{ left: `${pct}%` }} />
          </div>
          <div className="player-controls" data-nav-row>
            <button className="player-btn" data-nav-item onClick={() => seek(current - 10)} aria-label={t("Reculer de 10 secondes")}>
              <Icon name="back10" size={30} />
            </button>
            <button className="player-btn player-btn-main" data-nav-item onClick={toggle} aria-label={playing ? t("Pause") : t("Lecture")}>
              <Icon name={playing ? "pause" : "play"} size={30} />
            </button>
            <button className="player-btn" data-nav-item onClick={() => seek(current + 10)} aria-label={t("Avancer de 10 secondes")}>
              <Icon name="fwd10" size={30} />
            </button>
            <span className="player-time">
              {fmt(current)} <span className="player-time-total">/ {total ? fmt(total) : "--:--"}</span>
            </span>
            <button className="player-btn push" data-nav-item onClick={() => setMuted((m) => !m)} aria-label={muted ? t("Activer le son") : t("Couper le son")}>
              <Icon name={muted ? "mute" : "sound"} size={28} />
            </button>
            <button
              className="player-chip"
              data-nav-item
              onClick={() => setMenu((m) => !m)}
              aria-label={t("Audio et sous-titres")}
              aria-expanded={menu}
              title={t("Audio et sous-titres")}
            >
              <Icon name="audio" size={22} />
              <span>{audioLabel}</span>
            </button>
            {next && (
              <button
                className="player-chip"
                data-nav-item
                onClick={playNext}
                aria-label={t("Épisode suivant")}
                title={t("Épisode suivant : {code}", { code: episodeCode(next) })}
              >
                <Icon name="next" size={20} />
                <span>{t("Épisode suivant")}</span>
              </button>
            )}
            <button className="player-btn" data-nav-item onClick={fullscreen} aria-label={t("Plein écran")}>
              <Icon name="fullscreen" size={28} />
            </button>
          </div>
        </div>
      )}

      {menu && info && !error && !native && (
        <div className="player-panel" role="dialog" aria-label={t("Audio et sous-titres")} onClick={(e) => e.stopPropagation()}>
          <button className="player-panel-close" data-nav-item onClick={() => setMenu(false)} aria-label={t("Fermer")}>
            <Icon name="close" size={22} />
          </button>
          <div className="player-panel-cols" data-nav-row>
            <div className="player-panel-col" role="menu" aria-label={t("Audio")}>
              <p className="player-panel-title">{t("Audio")}</p>
              {audioTracks.map((tr) => (
                <button
                  key={tr.index}
                  role="menuitemradio"
                  aria-checked={tr.index === audio}
                  data-nav-item
                  className={`player-panel-item${tr.index === audio ? " active" : ""}`}
                  onClick={() => changeAudio(tr.index)}
                >
                  <PanelLabel label={trackLabel(tr)} />
                </button>
              ))}
            </div>
            <div className="player-panel-col" role="menu" aria-label={t("Sous-titres")}>
              <p className="player-panel-title">{t("Sous-titres")}</p>
              {[-1, ...textSubs.map((tk) => tk.index)].map((i) => (
                <button
                  key={i}
                  role="menuitemradio"
                  aria-checked={i === sub}
                  data-nav-item
                  className={`player-panel-item${i === sub ? " active" : ""}`}
                  onClick={() => changeSub(i)}
                >
                  <PanelLabel label={i < 0 ? t("Désactivés") : subtitleLabel(textSubs.find((tk) => tk.index === i)!)} />
                </button>
              ))}
              {imageSubs.map((tk) => (
                <p key={tk.index} className="player-panel-item is-unavailable" aria-disabled="true">
                  <PanelLabel label={`${subtitleLabel(tk)} · ${t("image · applications seulement")}`} />
                </p>
              ))}
              {imageSubs.length > 0 && (
                <p className="player-panel-note">
                  {t("Le navigateur n'affiche pas ces sous-titres (images). Ils s'affichent dans les applications Kinoria TV et iPhone.")}
                </p>
              )}
            </div>
          </div>
          <div className="player-panel-speed" role="radiogroup" aria-label={t("Vitesse")}>
            <p className="player-panel-title">{t("Vitesse")}</p>
            <div className="player-speed" data-nav-row>
              {SPEEDS.map((r) => (
                <button
                  key={r}
                  role="radio"
                  aria-checked={r === rate}
                  data-nav-item
                  className={r === rate ? "active" : ""}
                  onClick={() => {
                    setRate(r);
                    const v = video.current;
                    if (v) {
                      v.defaultPlaybackRate = r;
                      v.playbackRate = r;
                    }
                  }}
                >
                  {new Intl.NumberFormat(currentLang()).format(r)}×
                </button>
              ))}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

/** Panel entry: the language in large type, the rest (format, forced…) below it, as in the mockup. */
function PanelLabel({ label }: { label: string }) {
  const [head, ...rest] = label.split(" · ");
  return (
    <>
      <span>{head}</span>
      {rest.length > 0 && <small>{rest.join(" · ")}</small>}
    </>
  );
}
