import { useCallback, useEffect, useRef, useState } from "react";
import { api, episodeCode, img, saveProgress, type Episode, type Title } from "../api";
import { iosApp, nativePlayer, type NativeResult } from "../device";
import { currentLang, t } from "../i18n";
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
  /** HDR que le GPU n'a pas su convertir lors d'une conversion précédente : couleurs délavées. */
  tonemapOff?: boolean;
}

const fmt = (s: number) => {
  if (!isFinite(s) || s < 0) s = 0;
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = Math.floor(s % 60);
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${String(sec).padStart(2, "0")}` : `${m}:${String(sec).padStart(2, "0")}`;
};

/** Explique une erreur de lecture : on redemande brièvement le flux pour lire le message du serveur. */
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

/** Lecteur plein écran d'un film, ou d'un épisode de série quand episode (id chez la source) est donné. */
export function Player({ id, episode, onExit }: { id: number; episode?: number; onExit: () => void }) {
  // Les épisodes n'ont pas de fiche technique : pas de transcodage ni de badge pour eux pour l'instant.
  const base = episode ? `/api/titles/${id}/episodes/${episode}` : `/api/titles/${id}`;
  // Version choisie sur la page du film (?source=), transmise à chaque appel ; sinon le serveur prend celle par défaut.
  // Séries : version choisie pour toute la série, l'épisode est lu dans cette publication.
  const source = new URLSearchParams(window.location.search).get("source") ?? "";
  // Lecteur natif : version par défaut = la meilleure (4K, Dolby Vision), que la TV décode elle-même.
  const best = !source && !!nativePlayer();
  const caps = !source && !best ? capsParam() : "";
  const hevc = [episode ? "" : hevcParam(), source ? `source=${source}` : "", best ? "best=1" : "", caps].filter(Boolean).join("&");
  const video = useRef<HTMLVideoElement>(null);
  const wrap = useRef<HTMLDivElement>(null);
  const [info, setInfo] = useState<PlayInfo | null>(null);
  const [error, setError] = useState<string>();
  const [offset, setOffset] = useState(0);
  const [time, setTime] = useState(0);
  const [duration, setDuration] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [waiting, setWaiting] = useState(true);
  // Démarrage automatique refusé par le navigateur (iPhone, iPad : vidéo avec son lancée sans toucher récent).
  const [blocked, setBlocked] = useState(false);
  const [muted, setMuted] = useState(false);
  const [ui, setUi] = useState(true);
  const hideTimer = useRef<number>(undefined);
  const [tracks, setTracks] = useState<Track[]>([]);
  const [audio, setAudio] = useState(0);
  // Sous-titres : piste choisie (-1 : aucune) et session d'extraction du flux en cours (vide : pas d'extraction).
  const [sub, setSub] = useState(-1);
  const [sid, setSid] = useState("");
  // Application TV en arrière-plan : flux coupé (connexion du fournisseur rendue), repris au retour.
  const [suspended, setSuspended] = useState(false);
  const [reload, setReload] = useState(0);
  const [menu, setMenu] = useState(false);
  const menuOpen = useRef(false);
  menuOpen.current = menu;
  const techState = useTech(id, !episode, [source ? `source=${source}` : "", best ? "best=1" : "", caps].filter(Boolean).join("&"));
  const tech = techState === "error" ? null : techState;
  const pid = useProfile()?.id ?? 0;
  // Position de départ : ?t= imposé (« Recommencer » : t=0), sinon la position enregistrée du profil.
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
        // Pistes déjà connues (fichier déjà converti) : on part directement sur la langue préférée.
        setTracks(i.tracks ?? []);
        setAudio(pickAudio(i.tracks ?? []));
        document.title = `${i.title.name}${i.episode ? ` ${episodeCode(i.episode)}` : ""} – Kinoria`;
      })
      .catch((e) => !ac.signal.aborted && setError(e instanceof Error ? e.message : String(e)));
    return () => {
      ac.abort();
      document.title = "Kinoria";
    };
  }, [base, hevc]);

  // Départ à la position de reprise : le flux converti démarre directement à cet endroit ; un fichier lu tel quel
  // y est placé dès que ses métadonnées sont chargées.
  useEffect(() => {
    if (!info || resume === undefined || ready) return;
    if (info.mode === "remux" || info.mode === "transcode") {
      setOffset(resume);
      // Pistes déjà connues : les sous-titres texte sont extraits dès le départ, pour pouvoir les afficher sans relance.
      if ((info.tracks ?? []).some(isTextSubtitle)) {
        setSid(newSubtitleSession());
        setSub(pickSubtitle(info.tracks ?? []));
      }
    } else pendingSeek.current = resume;
    setReady(true);
  }, [info, resume, ready]);

  const next = info?.next;
  const playNext = useCallback(() => next && navigate(playPath(id, next.id, Number(source) || undefined), { replace: true }), [id, next, source]);

  // Remux et transcodage produisent un flux sans index : un saut relance la conversion à partir de la position voulue.
  const remux = info?.mode === "remux" || info?.mode === "transcode";
  const textSubs = tracks.filter(isTextSubtitle);
  const hasSubs = remux && textSubs.length > 0;
  // Sous-titres en image (PGS, VobSub) : le navigateur ne sait pas les afficher ; signalés dans le menu plutôt que tus.
  const imageSubs = tracks.filter((t) => t.kind === "subtitle" && !isTextSubtitle(t));
  const query = [hevc, remux && offset > 0 ? `start=${offset.toFixed(1)}` : "", remux && audio > 0 ? `audio=${audio}` : "", remux && sid ? `sid=${sid}` : ""]
    .filter(Boolean)
    .join("&");
  // Application TV : la lecture est confiée au lecteur natif (fichier d'origine), la page ne lit rien elle-même.
  const native = nativePlayer();
  const src = info && ready && !native ? `${base}/stream${query ? `?${query}` : ""}` : undefined;
  // Safari, iPhone, iPad : les conversions passent par une session HLS (voir hls.ts).
  const viaHLS = remux && needsHLS();
  const hls = useHLS(src, viaHLS, reload);
  useEffect(() => {
    if (hls.error) setError(hls.error);
  }, [hls.error]);

  const nativeStarted = useRef(false);
  useEffect(() => {
    if (!native || !info || resume === undefined || nativeStarted.current) return;
    nativeStarted.current = true;
    const q = [source ? `source=${source}` : "", best ? "best=1" : "", "direct=1"].filter(Boolean).join("&");
    // Application iOS : son lecteur (VLC) ne joint pas le cookie de session, il reçoit un jeton de lecture.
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
      }),
    ),
    );
  }, [native, info, resume, base, source, best, pid, id, episode, reload]);

  // Retour du lecteur natif : épisode suivant en fin d'épisode, message en cas d'erreur, sinon retour à la page.
  const nativeDone = useRef<(r: NativeResult) => void>(() => {});
  nativeDone.current = (r: NativeResult) => {
    if (r.error) setError(r.error);
    else if (r.ended && next) playNext();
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
  const current = remux ? offset + time : time;

  const seek = useCallback(
    (t: number) => {
      const v = video.current;
      if (!v) return;
      const total = duration || tech?.duration || (remux ? 0 : v.duration) || 0;
      t = Math.max(0, total ? Math.min(t, total - 1) : t);
      if (remux) {
        // Coupe tout de suite l'ancien flux : sinon le navigateur le garde ouvert plusieurs secondes
        // et le saut occupe brièvement une deuxième connexion chez le fournisseur.
        v.pause();
        v.removeAttribute("src");
        v.load();
        setTime(0);
        setOffset(t);
        // Nouveau flux : nouvelle session de sous-titres (temps des répliques comptés depuis le saut).
        if (hasSubs) setSid(newSubtitleSession());
      } else {
        v.currentTime = t;
      }
    },
    [duration, remux, tech?.duration, hasSubs],
  );

  // Pistes découvertes pendant la première conversion : langue audio préférée différente de la première piste, ou
  // sous-titres dans la langue habituelle, on relance à la position actuelle avec les bons réglages.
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

  // Première conversion de ce fichier : ffmpeg décrit ses pistes et sa durée au démarrage, on les récupère quelques
  // secondes après (la durée sert quand la source ne la déclare pas).
  const audioTracks = tracks.filter((t) => t.kind === "audio");
  // Traitement du son : annoncé par la session HLS (Safari, iOS), sinon déduit de la piste écoutée (le serveur
  // convertit un son multicanal en AAC 5.1 pour les autres navigateurs).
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

  // Changer de piste relance la conversion à la position actuelle (le flux converti ne contient qu'une piste).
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

  // Choisir des sous-titres : si le flux en cours n'en extrait pas (pistes découvertes pendant la lecture), il est
  // relancé à la position actuelle avec une session d'extraction.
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

  // Répliques extraites par le serveur, ajoutées au fil de la conversion à une piste de texte de la vidéo.
  // Leurs temps partent du début du flux converti, comme currentTime.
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
          // Au-dessus des commandes du lecteur (et de leur dégradé), en pourcentage de la hauteur de l'image.
          cue.snapToLines = false;
          cue.line = 80;
          tt.addCue(cue);
        }
        from = d.next;
        done = d.done;
      } catch {
        /* prochain essai au tour suivant */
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
    // Les commandes restent affichées tant que le menu audio est ouvert.
    // Un bouton sélectionné à la télécommande laisse plus de temps avant de masquer les commandes.
    const onControl = !!(document.activeElement as HTMLElement | null)?.closest(".player-controls");
    hideTimer.current = window.setTimeout(
      () => {
        if (video.current?.paused || menuOpen.current) return;
        setUi(false);
        // Commandes masquées : plus de bouton sélectionné, les flèches reviennent à l'avance et au recul.
        if ((document.activeElement as HTMLElement | null)?.closest(".player-controls")) (document.activeElement as HTMLElement).blur();
      },
      onControl ? 6000 : 3000,
    );
  }, []);

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.altKey || e.ctrlKey || e.metaKey) return;
      // Un bouton des commandes est sélectionné (télécommande) : flèches et OK lui reviennent (voir nav.ts).
      const onControl = !!(document.activeElement as HTMLElement | null)?.closest(".player-controls, .player-menu");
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

  // Menu ouvert : sélection sur l'élément actif ; refermé alors qu'on y était (télécommande) : retour sur son bouton.
  const menuWasOpen = useRef(false);
  useEffect(() => {
    if (menu) {
      const el = document.querySelector<HTMLElement>(".player-menu .player-menu-item.active") ?? document.querySelector<HTMLElement>(".player-menu .player-menu-item");
      el?.focus();
    } else if (menuWasOpen.current && (!document.activeElement || document.activeElement === document.body)) {
      document.querySelector<HTMLElement>(".player-menu-wrap > .player-btn")?.focus();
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

  // À la fermeture du lecteur (retour, épisode suivant), coupe le flux tout de suite : retiré de la page,
  // l'élément vidéo garderait sa connexion ouverte plusieurs secondes et occuperait une connexion du fournisseur.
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

  // En conversion, video.duration ne reflète que ce qui est déjà reçu : on préfère la durée du catalogue, puis celle de la fiche technique.
  const total = duration || tech?.duration || (remux ? 0 : (video.current?.duration ?? 0));
  const pct = total ? Math.min(100, (current / total) * 100) : 0;
  const movie = info?.title;

  // Sauvegarde de la position (reprise de lecture) : toutes les 15 s pendant la lecture, à la pause, à la fin et à la
  // sortie du lecteur. Rien n'est envoyé tant que la vidéo n'a pas démarré.
  const saveRef = useRef<(keepalive?: boolean) => void>(() => {});
  saveRef.current = (keepalive = false) => {
    if (!pid || !info || !started.current) return;
    saveProgress(pid, id, { episode, position: current, duration: total }, keepalive);
  };
  // Kinoria TV en arrière-plan (touche Accueil) : on enregistre la position et on coupe le flux ; au retour, la lecture
  // repart du même endroit (nouvelle conversion, ou repositionnement d'un fichier lu tel quel).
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
  // Réessayer après une erreur : même position, flux rouvert (nouvelle conversion si besoin).
  const retry = () => {
    const at = positionRef.current;
    setError(undefined);
    // Lecteur natif (TV, iPhone) : on le relance avec la même version.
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
    // Fermeture de l'onglet, rechargement ou retour vers une autre page : le composant n'est pas démonté.
    const leave = () => saveRef.current(true);
    window.addEventListener("pagehide", leave);
    return () => {
      window.removeEventListener("pagehide", leave);
      leave();
    };
  }, []);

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
          onClick={toggle}
          onDoubleClick={fullscreen}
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
            setWaiting(false);
          }}
          onTimeUpdate={(e) => setTime(e.currentTarget.currentTime)}
          onLoadedMetadata={(e) => {
            const v = e.currentTarget;
            v.play().catch((err: unknown) => {
              if (err instanceof DOMException && err.name === "NotAllowedError") {
                setBlocked(true);
                setWaiting(false);
              }
            });
            if (!remux && isFinite(v.duration)) setDuration(v.duration);
            // HLS d'une conversion en cours : la liste grandit, certains lecteurs partent près de sa fin comme pour
            // un direct. Le flux commence à la position demandée : on le reprend au début.
            if (viaHLS && v.currentTime > 0.5 && v.seekable.length > 0) v.currentTime = v.seekable.start(0);
            if (pendingSeek.current > 0) {
              v.currentTime = pendingSeek.current;
              pendingSeek.current = 0;
            }
          }}
          onError={onError}
          onEnded={() => {
            // Position réellement atteinte, pas la durée : un flux coupé avant la fin ne marque pas le titre comme vu.
            saveRef.current();
            // Fin bien avant la durée prévue : flux coupé (lecture arrêtée par l'administrateur, panne). On l'explique
            // au lieu de quitter ou de passer à l'épisode suivant.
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
          <span className="player-title">
            {movie.name}
            {info?.episode && (
              <span className="player-episode">
                {" "}
                {episodeCode(info.episode)}
                {info.episode.name ? ` · ${info.episode.name}` : ""}
              </span>
            )}
          </span>
        )}
        {info && (
          <span
            className="player-format"
            title={
              info.mode === "transcode"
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
                  : t("Fichier lu tel quel par le navigateur")
            }
          >
            {info.container.toUpperCase()}
            {(info.resolution || tech?.resolution) ? ` · ${info.resolution || tech?.resolution}` : ""}
            {(info.hdr || tech?.hdr) ? ` ${info.hdr || tech?.hdr}` : ""} · {info.mode === "transcode"
              ? info.tonemapOff
                ? t("transcodage · HDR non converti")
                : t("transcodage")
              : remux
                ? soundOut === "copy"
                  ? t("vidéo et son d'origine")
                  : soundOut === "surround" || soundOut === "aac51"
                    ? t("vidéo d'origine · son 5.1 converti")
                    : t("vidéo d'origine · son converti")
                : t("lecture directe")}
          </span>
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
              // Clavier : flèches ±10 s, Page précédente / suivante ±1 min, Début / Fin.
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
            <button className="player-btn" data-nav-item onClick={toggle} aria-label={playing ? t("Pause") : t("Lecture")}>
              <Icon name={playing ? "pause" : "play"} size={32} />
            </button>
            <button className="player-btn" data-nav-item onClick={() => seek(current - 10)} aria-label={t("Reculer de 10 secondes")}>
              <Icon name="back10" size={30} />
            </button>
            <button className="player-btn" data-nav-item onClick={() => seek(current + 10)} aria-label={t("Avancer de 10 secondes")}>
              <Icon name="fwd10" size={30} />
            </button>
            <button className="player-btn" data-nav-item onClick={() => setMuted((m) => !m)} aria-label={muted ? t("Activer le son") : t("Couper le son")}>
              <Icon name={muted ? "mute" : "sound"} size={28} />
            </button>
            <span className="player-time">
              {fmt(current)} / {total ? fmt(total) : "--:--"}
            </span>
            <span className="player-name">{info?.episode ? `${movie?.name} · ${episodeCode(info.episode)}` : movie?.name}</span>
            {(audioTracks.length > 1 || hasSubs || imageSubs.length > 0) && (
              <div className="player-menu-wrap push">
                <button
                  className="player-btn" data-nav-item
                  onClick={() => setMenu((m) => !m)}
                  aria-label={t("Audio et sous-titres")}
                  aria-expanded={menu}
                  title={t("Audio et sous-titres")}
                >
                  <Icon name="audio" size={28} />
                </button>
                {menu && (
                  <div className="player-menu" role="menu" aria-label={t("Audio et sous-titres")} data-nav-row>
                    {audioTracks.length > 1 && (
                      <>
                        <p className="player-menu-title">{t("Audio")}</p>
                        {audioTracks.map((tr) => (
                          <button
                            key={tr.index}
                            role="menuitemradio"
                            aria-checked={tr.index === audio}
                            data-nav-item className={`player-menu-item${tr.index === audio ? " active" : ""}`}
                            onClick={() => changeAudio(tr.index)}
                          >
                            <Icon name="check" size={18} />
                            <span>{trackLabel(tr)}</span>
                          </button>
                        ))}
                      </>
                    )}
                    {hasSubs && (
                      <>
                        <p className="player-menu-title">{t("Sous-titres")}</p>
                        {[-1, ...textSubs.map((t) => t.index)].map((i) => (
                          <button
                            key={i}
                            role="menuitemradio"
                            aria-checked={i === sub}
                            data-nav-item className={`player-menu-item${i === sub ? " active" : ""}`}
                            onClick={() => changeSub(i)}
                          >
                            <Icon name="check" size={18} />
                            <span>{i < 0 ? t("Désactivés") : subtitleLabel(textSubs.find((t) => t.index === i)!)}</span>
                          </button>
                        ))}
                      </>
                    )}
                    {imageSubs.length > 0 && (
                      <>
                        <p className="player-menu-title">{t("Sous-titres en image")}</p>
                        {imageSubs.map((t) => (
                          <p key={t.index} className="player-menu-item is-unavailable" aria-disabled="true">
                            <span>{subtitleLabel(t)}</span>
                          </p>
                        ))}
                        <p className="player-menu-note">
                          {t("Le navigateur n'affiche pas ces sous-titres (images). Ils s'affichent dans les applications Kinoria TV et iPhone.")}
                        </p>
                      </>
                    )}
                  </div>
                )}
              </div>
            )}
            {next && (
              <button
                data-nav-item className={`player-btn${audioTracks.length > 1 || hasSubs ? "" : " push"}`}
                onClick={playNext}
                aria-label={t("Épisode suivant")}
                title={t("Épisode suivant : {code}", { code: episodeCode(next) })}
              >
                <Icon name="next" size={28} />
              </button>
            )}
            <button data-nav-item className={`player-btn${next || audioTracks.length > 1 || hasSubs ? "" : " push"}`} onClick={fullscreen} aria-label={t("Plein écran")}>
              <Icon name="fullscreen" size={28} />
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
