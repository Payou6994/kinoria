import { useEffect, useRef, useState } from "react";
import { t } from "../i18n";

/**
 * Bande-annonce YouTube en boucle, sans commandes, via youtube-nocookie pour limiter le suivi.
 * Démarre après `delay` ms, s'affiche en fondu une fois chargée, et s'arrête au bout de `maxMs`.
 */
export function Trailer({ id, delay, muted = true, maxMs = 120_000, onEnd }: {
  id: string;
  delay: number;
  muted?: boolean;
  maxMs?: number;
  onEnd?: () => void;
}) {
  const [on, setOn] = useState(false);
  const [visible, setVisible] = useState(false);
  const frame = useRef<HTMLIFrameElement>(null);

  useEffect(() => {
    setOn(false);
    setVisible(false);
    const t = setTimeout(() => setOn(true), delay);
    return () => clearTimeout(t);
  }, [id, delay]);

  useEffect(() => {
    if (!on) return;
    // YouTube affiche ses commandes pendant les premières secondes : on ne montre la vidéo qu'après.
    const show = setTimeout(() => setVisible(true), 3500);
    const end = setTimeout(() => onEnd?.(), maxMs);
    return () => {
      clearTimeout(show);
      clearTimeout(end);
    };
  }, [on, maxMs, onEnd]);

  useEffect(() => {
    frame.current?.contentWindow?.postMessage(
      JSON.stringify({ event: "command", func: muted ? "mute" : "unMute", args: [] }),
      "*",
    );
  }, [muted, visible]);

  if (!on) return null;
  const params = new URLSearchParams({
    autoplay: "1",
    mute: "1",
    controls: "0",
    loop: "1",
    playlist: id,
    playsinline: "1",
    rel: "0",
    iv_load_policy: "3",
    disablekb: "1",
    enablejsapi: "1",
    origin: location.origin,
  });
  return (
    <div className={`trailer${visible ? " visible" : ""}`} aria-hidden="true">
      <iframe
        ref={frame}
        src={`https://www.youtube-nocookie.com/embed/${id}?${params}`}
        title={t("Bande-annonce")}
        allow="autoplay; encrypted-media"
        referrerPolicy="strict-origin-when-cross-origin"
        tabIndex={-1}
      />
    </div>
  );
}
