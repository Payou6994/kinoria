import { useEffect, type RefObject } from "react";
import { t } from "../i18n";

/**
 * Subtitles of a conversion: cues extracted by the server (session sid, track sub), added as the conversion goes to a
 * text track of the video. Their times start at the beginning of the converted stream, like currentTime.
 */
export function useSubtitles({ video, src, base, sid, sub }: {
  video: RefObject<HTMLVideoElement | null>;
  /** Address of the stream being played; undefined: nothing to show subtitles on. */
  src: string | undefined;
  base: string;
  /** Extraction session (empty: none). */
  sid: string;
  /** Chosen track (-1: none). */
  sub: number;
}) {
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
}
