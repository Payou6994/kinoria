import { useCallback, useEffect, useState, type RefObject } from "react";
import { needsHLS, useHLS } from "../hls";
import { t } from "../i18n";
import { cutStream } from "./useStream";

/**
 * Stream of the live player, always in the same video element. A new address starts again from an empty player; the old
 * stream is cut explicitly (otherwise the browser may keep its request open for a while, and with it the provider
 * connection). src undefined: nothing to play.
 */
export function useLiveStream(video: RefObject<HTMLVideoElement | null>, src: string | undefined) {
  const [waiting, setWaiting] = useState(true);
  const [blocked, setBlocked] = useState(false); // autoplay refused (iPhone, iPad)
  const [error, setError] = useState<string>();
  const [position, setPosition] = useState(0); // seconds played since the start of the stream

  const fail = (message: string) => {
    setWaiting(false);
    setError(message);
  };

  // Safari, iPhone, iPad: the channel goes through an HLS session (see hls.ts).
  const hls = useHLS(src, needsHLS());
  useEffect(() => {
    if (hls.error) fail(hls.error);
  }, [hls.error]);
  const playable = hls.url;
  useEffect(() => {
    setWaiting(true);
    setError(undefined);
    setPosition(0);
    const v = video.current;
    if (!v || !playable) return;
    v.src = playable;
    setBlocked(false);
    v.play().catch((err: unknown) => {
      if (err instanceof DOMException && err.name === "NotAllowedError") {
        setBlocked(true);
        setWaiting(false);
      }
    });
    return () => cutStream(v);
  }, [playable]);

  /** Shows why the stream stopped, if there is one. */
  const explainStop = useCallback(async () => {
    if (!video.current?.getAttribute("src")) return;
    setWaiting(false);
    if (!src) return;
    // The player doesn't expose the server's message: fetch it again (immediate refusal, no stream, if there is one).
    const ac = new AbortController();
    try {
      const r = await fetch(src, { signal: ac.signal });
      if (!r.ok) {
        setError((await r.text()).trim() || t("Chaîne indisponible."));
        return;
      }
    } catch {
      /* network */
    } finally {
      ac.abort();
    }
    setError(t("Cette chaîne ne peut pas être lue ici (format de diffusion non pris en charge par ce lecteur)."));
  }, [src]);

  return { waiting, setWaiting, blocked, setBlocked, error, setError, fail, position, setPosition, explainStop };
}
