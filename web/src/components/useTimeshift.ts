import { useState, type RefObject } from "react";
import type { Replay } from "../liverules";

/** Current picture of the video (same origin: the canvas can read it); undefined when there is none. */
function picture(v: HTMLVideoElement | null): string | undefined {
  if (!v?.videoWidth) return undefined;
  const c = document.createElement("canvas");
  c.width = v.videoWidth;
  c.height = v.videoHeight;
  c.getContext("2d")?.drawImage(v, 0, 0);
  try {
    return c.toDataURL("image/jpeg", 0.85);
  } catch {
    return undefined;
  }
}

/**
 * Replay and pause of a channel. No disk buffer: both play the provider's archive.
 * - replay (ticket #228): a programme of the channel, played from « from »;
 * - paused (ticket #229): live TV paused on an archived channel; the stream stops (its connection freed) and resumes
 *   from the archive at the paused minute. start: the programme airing then; still: last picture, kept on screen.
 */
export function useTimeshift(video: RefObject<HTMLVideoElement | null>, start: number, from: number) {
  const [replay, setReplay] = useState<Replay | null>(start ? { start, from: Math.max(start, from) } : null);
  const [paused, setPaused] = useState<{ at: number; start: number } | null>(null);
  const [still, setStill] = useState<string>();

  const pause = (progStart: number) => {
    if (video.current?.videoWidth) setStill(picture(video.current));
    setPaused({ at: Math.floor(Date.now() / 1000), start: progStart });
  };
  /** Plays from the archive; a pause ends (it kept the stream closed). */
  const playFrom = (r: Replay) => {
    setReplay(r);
    setPaused(null);
  };
  const resume = () => paused && playFrom({ start: paused.start, from: paused.at });
  /** Back to the live broadcast, of this channel or of another one. */
  const goLive = () => {
    setReplay(null);
    setPaused(null);
  };

  return { replay, playFrom, paused, still, pause, resume, goLive };
}
