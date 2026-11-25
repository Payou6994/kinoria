import { useCallback, useEffect, useRef, useState } from "react";
import { api, episodeCode, img, saveProgress, type Episode, type Title } from "../api";
import { hevcParam } from "../hevc";
import { Icon } from "../icons";
import { playPath } from "../paths";
import { useProfile } from "../profile";
import { resumeAt } from "../progress";
import { navigate } from "../router";
import { pickAudio, setPreferredAudioLang, trackLabel, type Track } from "../tracks";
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
    if (!r.ok) return (await r.text()).trim() || `Erreur du serveur (HTTP ${r.status}).`;
  } catch {
    return "Le serveur ne répond pas.";
  } finally {
    ac.abort();
  }
  if (mediaError?.code === MediaError.MEDIA_ERR_SRC_NOT_SUPPORTED || mediaError?.code === MediaError.MEDIA_ERR_DECODE) {
    return "Ce navigateur ne sait pas lire la vidéo de ce fichier (souvent du HEVC/H.265). Essayez Safari, Edge ou Chrome sous Windows.";
  }
  return "La lecture s'est interrompue.";
}

/** Lecteur plein écran d'un film, ou d'un épisode de série quand episode (id chez la source) est donné. */
export function Player({ id, episode, onExit }: { id: number; episode?: number; onExit: () => void }) {
  // Les épisodes n'ont pas de fiche technique : pas de transcodage ni de badge pour eux pour l'instant.
  const base = episode ? `/api/titles/${id}/episodes/${episode}` : `/api/titles/${id}`;
  // Version choisie sur la page du film (?source=), transmise à chaque appel ; sinon le serveur prend celle par défaut.
  const source = episode ? "" : (new URLSearchParams(window.location.search).get("source") ?? "");
  const hevc = [episode ? "" : hevcParam(), source ? `source=${source}` : ""].filter(Boolean).join("&");
  const video = useRef<HTMLVideoElement>(null);
  const wrap = useRef<HTMLDivElement>(null);
  const [info, setInfo] = useState<PlayInfo | null>(null);
  const [error, setError] = useState<string>();
  const [offset, setOffset] = useState(0);
  const [time, setTime] = useState(0);
  const [duration, setDuration] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [waiting, setWaiting] = useState(true);
  const [muted, setMuted] = useState(false);
  const [ui, setUi] = useState(true);
  const hideTimer = useRef<number>();
  const [tracks, setTracks] = useState<Track[]>([]);
  const [audio, setAudio] = useState(0);
  const [menu, setMenu] = useState(false);
  const menuOpen = useRef(false);
  menuOpen.current = menu;
  const techState = useTech(id, !episode);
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
    if (info.mode === "remux" || info.mode === "transcode") setOffset(resume);
    else pendingSeek.current = resume;
    setReady(true);
  }, [info, resume, ready]);

  const next = info?.next;
  const playNext = useCallback(() => next && navigate(playPath(id, next.id), { replace: true }), [id, next]);

  // Remux et transcodage produisent un flux sans index : un saut relance la conversion à partir de la position voulue.
  const remux = info?.mode === "remux" || info?.mode === "transcode";
  const query = [hevc, remux && offset > 0 ? `start=${offset.toFixed(1)}` : "", remux && audio > 0 ? `audio=${audio}` : ""]
    .filter(Boolean)
    .join("&");
  const src = info && ready ? `${base}/stream${query ? `?${query}` : ""}` : undefined;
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
      } else {
        v.currentTime = t;
      }
    },
    [duration, remux, tech?.duration],
  );

  // Première conversion de ce fichier : ffmpeg décrit ses pistes et sa durée au démarrage, on les récupère quelques
  // secondes après (la durée sert quand la source ne la déclare pas).
  const audioTracks = tracks.filter((t) => t.kind === "audio");
  const known = tracks.length > 0 && duration > 0;
  useEffect(() => {
    if (!remux || known || playing === false) return;
    const ac = new AbortController();
    let tries = 0;
    const timer = window.setInterval(() => {
      if (++tries > 5) return window.clearInterval(timer);
      fetch(`${base}/tracks${source ? `?source=${source}` : ""}`, { signal: ac.signal })
        .then(async (r) => {
          if (!r.ok) return;
          const d = Number(r.headers.get("X-Duration") ?? 0);
          if (d > 0) setDuration((cur) => cur || d);
          const t = (await r.json()) as Track[];
          if (!t.length) return;
          window.clearInterval(timer);
          setTracks(t);
          // Langue préférée différente de la première piste : on bascule à la position actuelle.
          const want = pickAudio(t);
          if (want !== audio) changeAudioRef.current(want, false);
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
    },
    [tracks, audio, current],
  );
  const changeAudioRef = useRef(changeAudio);
  changeAudioRef.current = changeAudio;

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
    hideTimer.current = window.setTimeout(() => !video.current?.paused && !menuOpen.current && setUi(false), 3000);
  }, []);

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.altKey || e.ctrlKey || e.metaKey) return;
      switch (e.key) {
        case " ":
        case "k":
          e.preventDefault();
          toggle();
          break;
        case "ArrowRight":
          seek(current + 10);
          break;
        case "ArrowLeft":
          seek(current - 10);
          break;
        case "f":
          fullscreen();
          break;
        case "m":
          setMuted((m) => !m);
          break;
        case "Escape":
          if (!document.fullscreenElement) onExit();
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
  const t = info?.title;

  // Sauvegarde de la position (reprise de lecture) : toutes les 15 s pendant la lecture, à la pause, à la fin et à la
  // sortie du lecteur. Rien n'est envoyé tant que la vidéo n'a pas démarré.
  const saveRef = useRef<(keepalive?: boolean) => void>(() => {});
  saveRef.current = (keepalive = false) => {
    if (!pid || !info || !started.current) return;
    saveProgress(pid, id, { episode, position: current, duration: total }, keepalive);
  };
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
    <div ref={wrap} className={`player${ui ? "" : " hide-ui"}`} onMouseMove={poke} onClick={poke}>
      {t?.backdrop && waiting && !error && <img className="player-backdrop" src={img(t.backdrop, "w1280")} alt="" />}
      {src && !error && (
        <video
          key={src}
          ref={video}
          src={src}
          autoPlay
          playsInline
          onClick={toggle}
          onDoubleClick={fullscreen}
          onPlay={() => setPlaying(true)}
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
            if (!remux && isFinite(v.duration)) setDuration(v.duration);
            if (pendingSeek.current > 0) {
              v.currentTime = pendingSeek.current;
              pendingSeek.current = 0;
            }
          }}
          onError={onError}
          onEnded={() => {
            // Position réellement atteinte, pas la durée : un flux coupé avant la fin ne marque pas le titre comme vu.
            saveRef.current();
            if (next) playNext();
            else onExit();
          }}
        />
      )}

      <div className="player-top">
        <button className="player-btn" onClick={onExit} aria-label="Retour">
          <Icon name="left" size={30} />
        </button>
        {t && (
          <span className="player-title">
            {t.name}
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
                ? "Transcodé en H.264 par le GPU du serveur"
                : remux
                  ? "Converti à la volée par le serveur"
                  : "Lu tel quel par le navigateur"
            }
          >
            {info.container.toUpperCase()}
            {(info.resolution || tech?.resolution) ? ` · ${info.resolution || tech?.resolution}` : ""}
            {(info.hdr || tech?.hdr) ? ` ${info.hdr || tech?.hdr}` : ""} · {info.mode === "transcode" ? "transcodage" : remux ? "conversion" : "lecture directe"}
          </span>
        )}
      </div>

      {(waiting || !info) && !error && <div className="player-spinner" aria-label="Chargement" />}

      {error && (
        <div className="player-error">
          <p>{error}</p>
          <button className="btn btn-play" onClick={onExit}>
            Retour
          </button>
        </div>
      )}

      {info && !error && (
        <div className="player-bottom">
          <div
            className="player-progress"
            role="slider"
            aria-label="Position"
            aria-valuemin={0}
            aria-valuemax={Math.round(total)}
            aria-valuenow={Math.round(current)}
            onClick={(e) => {
              if (!total) return;
              const r = e.currentTarget.getBoundingClientRect();
              seek(((e.clientX - r.left) / r.width) * total);
            }}
          >
            <div className="player-progress-fill" style={{ width: `${pct}%` }} />
            <div className="player-progress-knob" style={{ left: `${pct}%` }} />
          </div>
          <div className="player-controls">
            <button className="player-btn" onClick={toggle} aria-label={playing ? "Pause" : "Lecture"}>
              <Icon name={playing ? "pause" : "play"} size={32} />
            </button>
            <button className="player-btn" onClick={() => seek(current - 10)} aria-label="Reculer de 10 secondes">
              <Icon name="back10" size={30} />
            </button>
            <button className="player-btn" onClick={() => seek(current + 10)} aria-label="Avancer de 10 secondes">
              <Icon name="fwd10" size={30} />
            </button>
            <button className="player-btn" onClick={() => setMuted((m) => !m)} aria-label={muted ? "Activer le son" : "Couper le son"}>
              <Icon name={muted ? "mute" : "sound"} size={28} />
            </button>
            <span className="player-time">
              {fmt(current)} / {total ? fmt(total) : "--:--"}
            </span>
            <span className="player-name">{info?.episode ? `${t?.name} · ${episodeCode(info.episode)}` : t?.name}</span>
            {audioTracks.length > 1 && (
              <div className="player-menu-wrap push">
                <button
                  className="player-btn"
                  onClick={() => setMenu((m) => !m)}
                  aria-label="Langue audio"
                  aria-expanded={menu}
                  title="Langue audio"
                >
                  <Icon name="audio" size={28} />
                </button>
                {menu && (
                  <div className="player-menu" role="menu" aria-label="Langue audio">
                    <p className="player-menu-title">Audio</p>
                    {audioTracks.map((tr) => (
                      <button
                        key={tr.index}
                        role="menuitemradio"
                        aria-checked={tr.index === audio}
                        className={`player-menu-item${tr.index === audio ? " active" : ""}`}
                        onClick={() => changeAudio(tr.index)}
                      >
                        <Icon name="check" size={18} />
                        <span>{trackLabel(tr)}</span>
                      </button>
                    ))}
                  </div>
                )}
              </div>
            )}
            {next && (
              <button
                className={`player-btn${audioTracks.length > 1 ? "" : " push"}`}
                onClick={playNext}
                aria-label="Épisode suivant"
                title={`Épisode suivant : ${episodeCode(next)}`}
              >
                <Icon name="next" size={28} />
              </button>
            )}
            <button className={`player-btn${next || audioTracks.length > 1 ? "" : " push"}`} onClick={fullscreen} aria-label="Plein écran">
              <Icon name="fullscreen" size={28} />
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
