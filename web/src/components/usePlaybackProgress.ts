import { useEffect, useRef, useState, type RefObject } from "react";
import { api, saveProgress, sendCreditsEvent, type CreditsEvent } from "../api";
import { resumeAt } from "../progress";
import type { PlayInfo } from "./playerInfo";

export type ReportCredits = (kind: CreditsEvent["kind"], at: number, target?: number, keepalive?: boolean) => void;

/**
 * What the viewer does around the credits (ticket #273): leaving, seeking, skipping. Several viewings agreeing
 * correct the episode's markers on the server.
 */
export function useCreditsReport({ pid, id, info, duration }: { pid: number; id: number; info: PlayInfo | null; duration: number }): RefObject<ReportCredits> {
  const report = useRef<ReportCredits>(() => {});
  report.current = (kind, at, target = -1, keepalive = false) => {
    const ep = info?.episode;
    if (!pid || !ep?.uuid || !(at >= 0)) return;
    sendCreditsEvent(pid, { title: id, uuid: ep.uuid, season: ep.season, kind, at, target, duration: info?.duration || duration || 0 }, keepalive);
  };
  return report;
}

/** Start position: forced ?t= ("Start over": t=0), otherwise the profile's saved position; undefined until it is known. */
export function useResume({ pid, id, episode, pattern }: { pid: number; id: number; episode?: number; pattern?: string }): number | undefined {
  const startParam = new URLSearchParams(window.location.search).get("t");
  const [resume, setResume] = useState<number>();

  useEffect(() => {
    if (pattern) return setResume(0);
    if (startParam !== null) return setResume(Math.max(0, Number(startParam) || 0));
    if (!pid) return setResume(0);
    const ac = new AbortController();
    const key = episode ? String(episode) : "";
    api
      .progress(pid, id, ac.signal)
      .then((rows) => setResume(resumeAt(rows.find((r) => (r.episode ?? "") === key))))
      .catch(() => !ac.signal.aborted && setResume(0));
    return () => ac.abort();
  }, [pid, id, episode, startParam, pattern]);

  return resume;
}

/**
 * Saving the position (resume playback): every 15 s during playback, on pause, at the end and when leaving the player,
 * which is also reported (credits). Returns what saves it now. Nothing is sent until the video has started (ready).
 */
export function useSaveProgress({ pid, id, episode, ready, current, total, playing, report }: {
  pid: number;
  id: number;
  episode?: number;
  ready: () => boolean;
  current: number;
  total: number;
  playing: boolean;
  report: RefObject<ReportCredits>;
}): RefObject<(keepalive?: boolean) => void> {
  const at = useRef(0);
  at.current = current;
  const save = useRef<(keepalive?: boolean) => void>(() => {});
  save.current = (keepalive = false) => {
    if (!pid || !ready()) return;
    saveProgress(pid, id, { episode, position: current, duration: total }, keepalive);
  };
  useEffect(() => {
    if (!playing) return;
    const timer = window.setInterval(() => save.current(), 15000);
    return () => window.clearInterval(timer);
  }, [playing]);
  useEffect(() => {
    // Tab closed, page reloaded or navigating to another page: the component is not unmounted.
    const leave = () => {
      save.current(true);
      report.current("leave", at.current, -1, true);
    };
    window.addEventListener("pagehide", leave);
    return () => {
      window.removeEventListener("pagehide", leave);
      leave();
    };
  }, []);

  return save;
}
