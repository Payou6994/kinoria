import { useCallback, useEffect, useMemo, useRef, useState, type RefObject } from "react";
import { clampPosition } from "../playerrules";
import { newSubtitleSession } from "../tracks";
import type { ReportCredits } from "./usePlaybackProgress";

/**
 * Cuts the stream right away: otherwise the browser keeps it open for several seconds, and the next one briefly uses a
 * second provider connection.
 */
export function cutStream(v: HTMLVideoElement) {
  v.pause();
  v.removeAttribute("src");
  v.load();
}

/**
 * Where the stream starts and where it is. A conversion (remux, transcoding) has no index: moving in it starts another
 * one from the wanted position. A file played as is only has its video moved.
 */
export function useStream({ video, converted, hasSubs, audio, length }: {
  video: RefObject<HTMLVideoElement | null>;
  converted: boolean;
  /** Text subtitles known: a new conversion extracts them too. */
  hasSubs: boolean;
  audio: number;
  /** Duration in seconds, 0 when unknown. */
  length: number;
}) {
  // Start of the conversion being played, and position of the video in it.
  const [offset, setOffset] = useState(0);
  const [time, setTime] = useState(0);
  const [reload, setReload] = useState(0);
  // Subtitles extraction session of the current stream (empty: no extraction).
  const [sid, setSid] = useState("");
  // File played as is: position to go to as soon as its metadata is loaded.
  const pendingSeek = useRef(0);

  // A conversion started past 0 begins on the keyframe before that position (video copied): the server tells where,
  // under this token, and the displayed position is corrected (it was ahead by up to one GOP).
  const seekToken = useMemo(
    () => (converted && offset > 0 ? Array.from(crypto.getRandomValues(new Uint8Array(8)), (b) => b.toString(16).padStart(2, "0")).join("") : ""),
    // A new token for every new stream: position, track, subtitles session or reload.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [converted, offset, audio, sid, reload],
  );
  const [startFix, setStartFix] = useState(0);
  useEffect(() => setStartFix(0), [seekToken]);

  // Real start of the conversion (see seekToken): asked once playback begins, ffmpeg has muxed its first packets by
  // then. A few tries, the answer can lag slightly behind the first bytes.
  const fixedFor = useRef("");
  const fixStart = () => {
    const token = seekToken;
    if (!token || fixedFor.current === token) return;
    fixedFor.current = token;
    const want = offset;
    let tries = 0;
    const ask = () =>
      void fetch(`/api/seek-start?token=${token}`)
        .then((r) => (r.ok ? (r.json() as Promise<{ start: number }>) : Promise.reject(new Error(String(r.status)))))
        .then((r) => {
          const fix = r.start - want;
          if (fix <= 0 && fix > -60) setStartFix(fix);
        })
        .catch(() => {
          if (++tries < 5) window.setTimeout(ask, 600);
        });
    ask();
  };

  /**
   * Starts the conversion again at this position, where a new track is played from for instance. subs: with a new
   * subtitles session (cue times are counted from the start of the stream).
   */
  const restartAt = useCallback(
    (at: number, subs = hasSubs) => {
      setTime(0);
      setOffset(at);
      if (subs) setSid(newSubtitleSession());
    },
    [hasSubs],
  );

  /** Opens the stream again at this position, on a new video element (after an error, a pause in the background). */
  const reopenAt = useCallback(
    (at: number) => {
      if (converted) restartAt(at);
      else pendingSeek.current = at;
      setReload((n) => n + 1);
    },
    [converted, restartAt],
  );

  const seek = useCallback(
    (to: number) => {
      const v = video.current;
      if (!v) return;
      const at = clampPosition(to, length || (converted ? 0 : v.duration) || 0);
      if (!converted) {
        v.currentTime = at;
        return;
      }
      cutStream(v);
      // Always a new video element: back to the position the stream already started at (« −10 s » in the first
      // seconds), nothing else changes and the emptied one stayed black.
      reopenAt(at);
    },
    [video, length, converted, reopenAt],
  );

  return { offset, setTime, reload, sid, pendingSeek, seekToken, position: converted ? offset + startFix + time : time, fixStart, restartAt, reopenAt, seek };
}

/**
 * Seeks of the viewer. Steps of 10 s: a conversion starts again at each seek, at the provider too. Steps in a row are
 * added up, shown at once (current), and played when they stop.
 */
export function useSeeking({ position, converted, length, seek, report }: {
  position: number;
  converted: boolean;
  length: number;
  seek: (to: number) => void;
  report: RefObject<ReportCredits>;
}) {
  // Position being chosen, and where the steps started from.
  const [jump, setJump] = useState<number>();
  const jumpFrom = useRef<number>(undefined);
  const jumpTimer = useRef<number>(undefined);
  const current = jump ?? position;

  /** Goes there now; steps still waiting to be played are dropped, they would bring the viewer back. */
  const jumpTo = (to: number) => {
    window.clearTimeout(jumpTimer.current);
    setJump(undefined);
    jumpFrom.current = undefined;
    seek(to);
  };
  const userSeek = (to: number) => {
    report.current("seek", jumpFrom.current ?? current, to);
    jumpTo(to);
  };
  const step = (delta: number) => {
    const to = clampPosition(current + delta, length);
    if (!converted) return userSeek(to);
    jumpFrom.current ??= current;
    setJump(to);
    window.clearTimeout(jumpTimer.current);
    jumpTimer.current = window.setTimeout(() => seekNow.current(to), 400);
  };
  const seekNow = useRef(userSeek);
  seekNow.current = userSeek;
  useEffect(() => () => window.clearTimeout(jumpTimer.current), []);

  return { current, userSeek, jumpTo, step };
}

/**
 * Kinoria TV in the background (Home key): saves the position and cuts the stream (provider connection released); on
 * return, playback resumes from the same place.
 */
export function useBackgroundCut({ video, src, current, save, reopenAt }: {
  video: RefObject<HTMLVideoElement | null>;
  src: string | undefined;
  current: number;
  save: RefObject<(keepalive?: boolean) => void>;
  reopenAt: (at: number) => void;
}) {
  const [suspended, setSuspended] = useState(false);
  const suspendedAt = useRef(0);
  const position = useRef(0);
  position.current = current;
  const resume = useRef<() => void>(() => {});
  resume.current = () => {
    if (!suspended) return;
    setSuspended(false);
    reopenAt(suspendedAt.current);
  };
  useEffect(() => {
    const hide = () => {
      const v = video.current;
      if (!v || !src) return;
      suspendedAt.current = position.current;
      save.current(true);
      cutStream(v);
      setSuspended(true);
    };
    const show = () => resume.current();
    window.addEventListener("kinoria-hide", hide);
    window.addEventListener("kinoria-show", show);
    return () => {
      window.removeEventListener("kinoria-hide", hide);
      window.removeEventListener("kinoria-show", show);
    };
  }, [src]);
}
