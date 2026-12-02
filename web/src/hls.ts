import { useEffect, useState } from "react";
import { t } from "./i18n";

/**
 * HLS playback: Safari (iPhone, iPad, Mac) and the Kinoria iOS application don't play converted streams sent
 * on the fly (conversions, live TV). For them, the server opens an HLS session (?hls=1) and returns the address of
 * its playlist, which the video plays natively. ?hls=1 in the page address forces this mode to try it.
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
  audio?: string; // audio processing: aac (converted), copy (original), surround (converted to 5.1)
}

async function open(src: string, signal: AbortSignal): Promise<Session> {
  const r = await fetch(`${src}${src.includes("?") ? "&" : "?"}hls=1`, { signal });
  if (!r.ok) throw new Error((await r.text()).trim() || t("Erreur du serveur (HTTP {status}).", { status: r.status }));
  return r.json() as Promise<Session>;
}

/** Closes the session: the server stops the conversion and releases the provider connection without waiting. */
function close(id: string) {
  void fetch(`/api/hls/${id}`, { method: "DELETE", keepalive: true }).catch(() => {});
}

/**
 * Address to give the video to play src: src itself, or the HLS playlist of a session opened for it (enabled).
 * A new address (seek, track, channel) or a new reload closes the previous session and opens another one.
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
  // Result of a previous session: not yet the one for this address.
  return state.for === key ? { url: state.url, error: state.error, audio: state.audio } : {};
}
