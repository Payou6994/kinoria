import { useEffect, useState } from "react";
import { t } from "./i18n";

/**
 * Lecture HLS : Safari (iPhone, iPad, Mac) et l'application Kinoria iOS ne lisent pas les flux convertis envoyés au fil
 * de l'eau (conversions, TV en direct). Pour eux, le serveur ouvre une session HLS (?hls=1) et renvoie l'adresse de
 * sa liste de lecture, que la vidéo lit nativement. ?hls=1 dans l'adresse de la page force ce mode pour l'essayer.
 */
let cached: boolean | undefined;

export function needsHLS(): boolean {
  if (cached !== undefined) return cached;
  const forced = new URLSearchParams(window.location.search).get("hls");
  if (forced === "1" || forced === "0") return (cached = forced === "1");
  const ua = navigator.userAgent;
  const ios = /iPhone|iPad|iPod|KinoriaiOS/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1);
  const safari = /Version\/[\d.]+.*Safari\//.test(ua) && !/Chrome|Chromium|Edg|OPR|Android/.test(ua);
  cached = (ios || safari) && document.createElement("video").canPlayType("application/vnd.apple.mpegurl") !== "";
  return cached;
}

interface Session {
  id: string;
  url: string;
  audio?: string; // traitement du son : aac (converti), copy (d'origine), surround (converti en 5.1)
}

async function open(src: string, signal: AbortSignal): Promise<Session> {
  const r = await fetch(`${src}${src.includes("?") ? "&" : "?"}hls=1`, { signal });
  if (!r.ok) throw new Error((await r.text()).trim() || t("Erreur du serveur (HTTP {status}).", { status: r.status }));
  return r.json() as Promise<Session>;
}

/** Ferme la session : le serveur arrête la conversion et libère la connexion du fournisseur sans attendre. */
function close(id: string) {
  void fetch(`/api/hls/${id}`, { method: "DELETE", keepalive: true }).catch(() => {});
}

/**
 * Adresse à donner à la vidéo pour lire src : src lui-même, ou la liste HLS d'une session ouverte pour lui (enabled).
 * Une nouvelle adresse (saut, piste, chaîne) ou un nouveau reload ferme la session précédente et en ouvre une autre.
 */
export function useHLS(src: string | undefined, enabled: boolean, reload = 0): { url?: string; error?: string; audio?: string } {
  const [state, setState] = useState<{ for?: string; url?: string; error?: string; audio?: string }>({});
  const key = src && enabled ? `${src}#${reload}` : undefined;
  useEffect(() => {
    if (!key || !src) return;
    const ac = new AbortController();
    let id = "";
    setState({ for: key });
    open(src, ac.signal)
      .then((s) => {
        id = s.id;
        if (ac.signal.aborted) close(s.id);
        else setState({ for: key, url: s.url, audio: s.audio });
      })
      .catch((e) => !ac.signal.aborted && setState({ for: key, error: e instanceof Error ? e.message : String(e) }));
    return () => {
      ac.abort();
      if (id) close(id);
    };
  }, [key, src]);
  if (!enabled) return { url: src };
  // Résultat d'une session précédente : pas encore celle de cette adresse.
  return state.for === key ? { url: state.url, error: state.error, audio: state.audio } : {};
}
