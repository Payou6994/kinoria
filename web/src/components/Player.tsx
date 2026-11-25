import { useCallback, useEffect, useRef, useState } from "react";
import { img, type Title } from "../api";
import { hevcParam } from "../hevc";
import { Icon } from "../icons";
import { useTech } from "./TechInfo";

interface PlayInfo {
  mode: "direct" | "remux" | "transcode";
  container: string;
  duration: number;
  title: Title;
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
    return "Ce navigateur ne sait pas lire la vidéo de ce fichier (souvent du HEVC/H.265). Essayez Safari ou Edge, ou attendez le transcodage, prévu à l'étape suivante.";
  }
  return "La lecture s'est interrompue.";
}

export function Player({ id, onExit }: { id: number; onExit: () => void }) {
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
  const techState = useTech(id, true);
  const tech = techState === "error" ? null : techState;

  useEffect(() => {
    const ac = new AbortController();
    const q = hevcParam();
    fetch(`/api/titles/${id}/play${q ? `?${q}` : ""}`, { signal: ac.signal })
      .then(async (r) => {
        if (!r.ok) throw new Error((await r.text()).trim() || `HTTP ${r.status}`);
        return r.json() as Promise<PlayInfo>;
      })
      .then((i) => {
        setInfo(i);
        setDuration(i.duration || 0);
        document.title = `${i.title.name} – Bingarr`;
      })
      .catch((e) => !ac.signal.aborted && setError(e instanceof Error ? e.message : String(e)));
    return () => {
      ac.abort();
      document.title = "Bingarr";
    };
  }, [id]);

  // Remux et transcodage produisent un flux sans index : un saut relance la conversion à partir de la position voulue.
  const remux = info?.mode === "remux" || info?.mode === "transcode";
  const query = [hevcParam(), remux && offset > 0 ? `start=${offset.toFixed(1)}` : ""].filter(Boolean).join("&");
  const src = info ? `/api/titles/${id}/stream${query ? `?${query}` : ""}` : undefined;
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
    hideTimer.current = window.setTimeout(() => !video.current?.paused && setUi(false), 3000);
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

  const onError = async () => {
    if (!src) return;
    setError(await explain(src, video.current?.error ?? null));
  };

  // En conversion, video.duration ne reflète que ce qui est déjà reçu : on préfère la durée du catalogue, puis celle de la fiche technique.
  const total = duration || tech?.duration || (remux ? 0 : (video.current?.duration ?? 0));
  const pct = total ? Math.min(100, (current / total) * 100) : 0;
  const t = info?.title;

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
          }}
          onWaiting={() => setWaiting(true)}
          onPlaying={() => setWaiting(false)}
          onTimeUpdate={(e) => setTime(e.currentTarget.currentTime)}
          onLoadedMetadata={(e) => !remux && isFinite(e.currentTarget.duration) && setDuration(e.currentTarget.duration)}
          onError={onError}
          onEnded={onExit}
        />
      )}

      <div className="player-top">
        <button className="player-btn" onClick={onExit} aria-label="Retour">
          <Icon name="left" size={30} />
        </button>
        {t && <span className="player-title">{t.name}</span>}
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
            {tech?.resolution ? ` · ${tech.resolution}` : ""}
            {tech?.hdr ? ` ${tech.hdr}` : ""} · {info.mode === "transcode" ? "transcodage" : remux ? "conversion" : "lecture directe"}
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
            <span className="player-name">{t?.name}</span>
            <button className="player-btn push" onClick={fullscreen} aria-label="Plein écran">
              <Icon name="fullscreen" size={28} />
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
