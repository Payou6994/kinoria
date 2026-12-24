import { useRef, type RefObject } from "react";
import { sendCreditsEvent, type CreditsEvent } from "../api";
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
