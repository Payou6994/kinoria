import { useCallback, useEffect, useRef, useState } from "react";
import { episodeCode, img } from "../api";
import { nativeBest, nativePlayer } from "../device";
import { errorText, t } from "../i18n";
import { useHLS, needsHLS } from "../hls";
import { capsParam, hevcParam } from "../hevc";
import { Icon } from "../icons";
import { playPath } from "../paths";
import { useProfile } from "../profile";
import { endedEarly, keyAction, soundOutput, streamQuery } from "../playerrules";
import { playerParam } from "../playerid";
import { navigate } from "../router";
import {
  isTextSubtitle,
  pickAudio,
  pickSubtitle,
  setPreferredAudioLang,
  setPreferredSubtitle,
  trackLabel,
  type Track,
} from "../tracks";
import { explain, type PlayInfo } from "./playerInfo";
import { PlayerControls } from "./PlayerControls";
import { PlayerCredits } from "./PlayerCredits";
import { PlayerError } from "./PlayerError";
import { PlayerPanel } from "./PlayerPanel";
import { PlayerTop } from "./PlayerTop";
import { useTech } from "./TechInfo";
import { useNativePlayback } from "./useNativePlayback";
import { useCreditsReport, useResume, useSaveProgress } from "./usePlaybackProgress";
import { usePlayerUi, useVideoTap } from "./usePlayerUi";
import { cutStream, useBackgroundCut, useSeeking, useStream } from "./useStream";
import { useSubtitles } from "./useSubtitles";

/**
 * Full-screen player for a movie, or for a series episode when episode (id at the source) is given.
 * With pattern (a bundled test pattern, #288) it plays that pattern: no version, no resume, no progress, no credits.
 */
export function Player({ id, episode, pattern, onExit }: { id: number; episode?: number; pattern?: string; onExit: () => void }) {
  const base = pattern ? `/api/patterns/${pattern}` : episode ? `/api/titles/${id}/episodes/${episode}` : `/api/titles/${id}`;
  // Version chosen on the movie page (?source=), passed on every call; otherwise the server picks the default one.
  // Series: version chosen for the whole series, the episode is played from that release.
  const source = pattern ? "" : (new URLSearchParams(window.location.search).get("source") ?? "");
  // Native player: default version = the best (4K, Dolby Vision), which the TV decodes itself.
  const best = !pattern && !source && !!nativePlayer();
  const caps = !pattern && !source && !best ? capsParam() : "";
  const hevc = [hevcParam(), source ? `source=${source}` : "", best ? nativeBest() : "", caps].filter(Boolean).join("&");
  const video = useRef<HTMLVideoElement>(null);
  const [info, setInfo] = useState<PlayInfo | null>(null);
  const [error, setError] = useState<string>();
  const [duration, setDuration] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [waiting, setWaiting] = useState(true);
  // Autoplay refused by the browser (iPhone, iPad: video with sound started without a recent tap).
  const [blocked, setBlocked] = useState(false);
  const [muted, setMuted] = useState(false);
  const { ui, setUi, poke, menu, setMenu, menuOpen } = usePlayerUi(video);
  const [tracks, setTracks] = useState<Track[]>([]);
  const [audio, setAudio] = useState(0);
  // Subtitles: chosen track (-1: none).
  const [sub, setSub] = useState(-1);
  // Playback speed: kept for this playback (a new stream, after a seek or a track change, starts at it again).
  const [rate, setRate] = useState(1);
  const techState = useTech(id, !episode && !pattern, [source ? `source=${source}` : "", best ? nativeBest() : "", caps].filter(Boolean).join("&"));
  const tech = techState === "error" ? null : techState;
  const pid = useProfile()?.id ?? 0;
  const resume = useResume({ pid, id, episode, pattern });
  const [ready, setReady] = useState(false);
  const started = useRef(false);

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

  const next = info?.next;
  const playNext = useCallback(() => next && navigate(playPath(id, next.id, Number(source) || undefined), { replace: true }), [id, next, source]);

  // Remux and transcoding produce a stream without an index: a seek restarts the conversion from the wanted position.
  const remux = info?.mode === "remux" || info?.mode === "transcode";
  const textSubs = tracks.filter(isTextSubtitle);
  const hasSubs = remux && textSubs.length > 0;
  // Image subtitles (PGS, VobSub): the browser can't display them; flagged in the menu rather than hidden.
  const imageSubs = tracks.filter((t) => t.kind === "subtitle" && !isTextSubtitle(t));
  const length = duration || tech?.duration || 0;
  const { offset, setTime, reload, sid, pendingSeek, seekToken, position, fixStart, restartAt, reopenAt, seek } = useStream({ video, converted: remux, hasSubs, audio, length });

  // Starting at the resume position: the converted stream starts right there; a file played as is
  // is seeked there as soon as its metadata is loaded.
  useEffect(() => {
    if (!info || resume === undefined || ready) return;
    if (remux) {
      // Tracks already known: text subtitles are extracted from the start, so they can be shown without a restart.
      restartAt(resume, hasSubs);
      if (hasSubs) setSub(pickSubtitle(tracks));
    } else pendingSeek.current = resume;
    setReady(true);
  }, [info, resume, ready]);

  const query = streamQuery({ player: playerParam, version: hevc, converted: remux, offset, seekToken, audio, sid });
  // TV application: playback is handed to the native player (original file), the page plays nothing itself.
  const native = nativePlayer();
  const src = info && ready && !native ? `${base}/stream${query ? `?${query}` : ""}` : undefined;
  // Safari, iPhone, iPad: conversions go through an HLS session (see hls.ts).
  const viaHLS = remux && needsHLS();
  const hls = useHLS(src, viaHLS, reload);
  useEffect(() => {
    if (hls.error) setError(hls.error);
  }, [hls.error]);

  const report = useCreditsReport({ pid, id, info, duration });
  const rearmNative = useNativePlayback({
    native, info, resume, base, source, best, pid, id, episode, pattern, reload,
    quality: [info?.resolution || tech?.resolution, info?.hdr || tech?.hdr].filter(Boolean).join(" · "),
    report,
    onNext: next ? playNext : undefined,
    onExit,
    onError: setError,
  });

  const { current, userSeek, jumpTo, step } = useSeeking({ position, converted: remux, length, seek, report });

  // Tracks discovered during the first conversion: preferred audio language different from the first track, or
  // subtitles in the usual language, restart at the current position with the right settings.
  const discoverRef = useRef<(t: Track[]) => void>(() => {});
  discoverRef.current = (t: Track[]) => {
    const wantAudio = pickAudio(t);
    const wantSub = pickSubtitle(t, wantAudio);
    if (wantAudio === audio && wantSub < 0) return;
    setAudio(wantAudio);
    setSub(wantSub);
    restartAt(current, wantSub >= 0);
  };

  // First conversion of this file: ffmpeg describes its tracks and duration at startup, fetch them a few
  // seconds later (the duration is used when the source doesn't declare it).
  const audioTracks = tracks.filter((t) => t.kind === "audio");
  const listened = audioTracks.find((t) => t.index === audio);
  const soundOut = soundOutput(hls.audio, listened?.channels);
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
      restartAt(current);
    },
    [tracks, audio, current, restartAt],
  );

  // Choosing subtitles: if the current stream doesn't extract any (tracks discovered during playback), it is
  // restarted at the current position with an extraction session.
  const changeSub = (index: number) => {
    setMenu(false);
    setPreferredSubtitle(index < 0 ? "off" : (tracks.find((t) => t.kind === "subtitle" && t.index === index)?.lang ?? "off"));
    setSub(index);
    if (index >= 0 && !sid && remux) restartAt(current, true); // i18n-ignore
  };

  useSubtitles({ video, src: pattern ? undefined : src, base, sid, sub });

  const toggle = useCallback(() => {
    const v = video.current;
    if (!v) return;
    if (v.paused) void v.play();
    else v.pause();
  }, []);

  const fullscreen = useCallback(() => {
    if (document.fullscreenElement) void document.exitFullscreen();
    // The page rather than the player: the next episode is another player, and full screen ended with this one.
    else void document.documentElement.requestFullscreen?.().catch(() => {});
  }, []);

  const { coarse, onVideoTap } = useVideoTap({ video, ui, setUi, poke, toggle, step });

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.altKey || e.ctrlKey || e.metaKey) return;
      // A control button is selected (remote): arrows and OK belong to it (see nav.ts). The panel, the error box and the
      // top bar too: OK there paused the film instead of choosing.
      const onControl = !!(document.activeElement as HTMLElement | null)?.closest(
        ".player-controls, .player-panel, .player-error, .player-top, .player-start, .player-skip, .player-next",
      );
      const action = keyAction(e.key, onControl);
      if (!action) return;
      if (action === "toggle") {
        e.preventDefault();
        toggle();
      } else if (action === "forward") step(10);
      else if (action === "back") step(-10);
      else if (action === "fullscreen") fullscreen();
      else if (action === "mute") setMuted((m) => !m);
      else if (action === "escape") {
        if (menuOpen.current) setMenu(false);
        else if (!document.fullscreenElement) onExit();
      }
      poke();
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [toggle, seek, fullscreen, poke, onExit, current]);

  useEffect(() => {
    if (video.current) video.current.muted = muted;
  }, [muted]);

  // When the player closes (back, next episode), cut the stream right away: once removed from the page,
  // the video element would keep its connection open for several seconds and hold a provider connection.
  useEffect(() => {
    const v = video.current;
    return () => {
      if (v) cutStream(v);
    };
  }, [src]);

  const onError = async () => {
    if (!src) return;
    setError(await explain(src, video.current?.error ?? null));
  };

  // While converting, video.duration only reflects what has been received so far: prefer the catalogue duration, then the technical info's.
  const total = length || (remux ? 0 : (video.current?.duration ?? 0));
  const movie = info?.title;

  const save = useSaveProgress({ pid, id, episode, ready: () => !!info && started.current && !pattern, current, total, playing, report });
  useBackgroundCut({ video, src, current, save, reopenAt });
  // Retry after an error: same position, stream reopened (new conversion if needed).
  const retry = () => {
    setError(undefined);
    // Native player (TV, iPhone): start it again with the same version.
    rearmNative();
    reopenAt(current);
  };

  // Version played (mockup « Lecteur Kinoria »): quality pills in the top bar.
  const pills = info ? [info.resolution || tech?.resolution, info.hdr || tech?.hdr].filter((q): q is string => !!q) : [];
  // Menu button: language and format of the audio being played (« FRANÇAIS · E-AC3 5.1 »).
  const audioLabel = listened ? trackLabel(listened) : t("Audio et sous-titres");

  return (
    <div className={`player${ui ? "" : " hide-ui"}`} onMouseMove={poke} onClick={poke} data-nav-seek>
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
            save.current();
          }}
          onWaiting={() => setWaiting(true)}
          onPlaying={() => {
            started.current = true;
            fixStart();
            setWaiting(false);
          }}
          // Re-rendered once per displayed second instead of four times a second (the whole player was
          // redrawn on every timeupdate); the position used by seeks and saves lags by less than a second.
          onTimeUpdate={(e) => {
            const t = e.currentTarget.currentTime;
            setTime((prev) => (Math.floor(prev) === Math.floor(t) ? prev : t));
          }}
          onLoadedMetadata={(e) => {
            const v = e.currentTarget;
            v.defaultPlaybackRate = rate;
            v.playbackRate = rate;
            v.muted = muted; // a new stream is a new video element, with its sound on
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
            save.current();
            // Ended well before the expected duration: stream cut (playback stopped by the administrator, failure). Explain it
            // instead of leaving or moving to the next episode.
            if (src && endedEarly(current, total)) {
              void explain(src, null).then(setError);
              return;
            }
            if (next) playNext();
            else onExit();
          }}
        />
      )}

      <PlayerTop info={info} pills={pills} soundOut={soundOut} onExit={onExit} />

      {(waiting || !info) && !error && !blocked && <div className="player-spinner" role="status" aria-label={t("Chargement")} />}
      {blocked && !error && (
        <button className="player-start" data-nav-item onClick={() => void video.current?.play()} aria-label={t("Lancer la lecture")}>
          <Icon name="play" size={44} />
        </button>
      )}

      {error && <PlayerError message={error} onRetry={retry} onExit={onExit} />}

      {info && !error && !native && (
        <PlayerControls
          current={current}
          total={total}
          playing={playing}
          muted={muted}
          menu={menu}
          audioLabel={audioLabel}
          next={next}
          onSeek={userSeek}
          onStep={step}
          onToggle={toggle}
          onMute={() => setMuted((m) => !m)}
          onMenu={() => setMenu((m) => !m)}
          onNext={() => {
            report.current("skip-credits", current);
            playNext();
          }}
          onFullscreen={fullscreen}
        />
      )}

      {info && !error && !native && (
        <PlayerCredits
          current={current}
          running={playing && !waiting}
          hidden={menu}
          intro={info.intro}
          credits={info.credits}
          next={next}
          fallbackImage={movie?.backdrop}
          onSkip={(to) => {
            report.current("skip-intro", current, to);
            jumpTo(to);
          }}
          onNext={(byViewer) => {
            if (byViewer) report.current("skip-credits", current);
            playNext();
          }}
        />
      )}

      {menu && info && !error && !native && (
        <PlayerPanel
          audioTracks={audioTracks}
          audio={audio}
          onAudio={changeAudio}
          textSubs={textSubs}
          imageSubs={imageSubs}
          sub={sub}
          onSub={changeSub}
          rate={rate}
          onRate={(r) => {
            setRate(r);
            const v = video.current;
            if (v) {
              v.defaultPlaybackRate = r;
              v.playbackRate = r;
            }
          }}
          onClose={() => setMenu(false)}
        />
      )}
    </div>
  );
}

