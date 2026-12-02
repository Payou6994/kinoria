import { useCallback, useEffect, useState } from "react";
import { api, type Episode, type Progress, type Title } from "./api";
import { playPath, titlePath } from "./paths";
import { navigate } from "./router";
import { useProfile } from "./profile";

/** Below this position (seconds), playback hasn't really started: start again from the beginning. */
export const MIN_RESUME = 30;

/** Positions of the current profile in a title (movie or episodes of a series), reloaded on each opening; reload
 * re-reads them after a change (marked watched / not watched). */
export function useProgress(id: number): [Progress[] | null, () => void] {
  const pid = useProfile()?.id ?? 0;
  const [rows, setRows] = useState<Progress[] | null>(null);
  const [n, setN] = useState(0);
  useEffect(() => {
    if (!pid) return;
    const ac = new AbortController();
    api
      .progress(pid, id, ac.signal)
      .then(setRows)
      .catch(() => !ac.signal.aborted && setRows([]));
    return () => ac.abort();
  }, [pid, id, n]);
  useEffect(() => setRows(null), [pid, id]);
  return [rows, useCallback(() => setN((x) => x + 1), [])];
}

/** Resume position of a progress line (0: from the beginning). A few seconds back to get one's bearings. */
export function resumeAt(p?: Progress): number {
  if (!p || p.finished || p.position < MIN_RESUME) return 0;
  return Math.max(0, p.position - 5);
}

/** Fraction already watched (0 to 1), for progress bars. */
export function watched(p?: { position: number; duration: number; finished?: boolean }): number {
  if (!p) return 0;
  if (p.finished) return 1;
  if (!p.duration || p.position < MIN_RESUME) return 0;
  return Math.min(1, p.position / p.duration);
}

/**
 * What the main button of a series starts: the current episode if not finished, otherwise the next, otherwise the
 * first. resume is true when resuming in the middle of an episode.
 */
export function seriesTarget(episodes: Episode[], rows: Progress[]): { episode?: Episode; resume: boolean } {
  const last = rows[0];
  const i = last ? episodes.findIndex((e) => String(e.id) === last.episode) : -1;
  if (i < 0) return { episode: episodes[0], resume: false };
  if (!last.finished) return { episode: episodes[i], resume: last.position >= MIN_RESUME };
  return { episode: episodes[i + 1] ?? episodes[0], resume: false };
}

/**
 * Starts a title from a banner or a preview: a movie directly; a series at the current episode (otherwise the
 * next, otherwise the first), like the button on its details page. On failure, the details page opens.
 */
export async function playTitle(t: Title, pid: number | undefined) {
  if (t.kind !== "series") {
    navigate(playPath(t.id));
    return;
  }
  try {
    const [{ episodes }, rows] = await Promise.all([api.episodes(t.id), pid ? api.progress(pid, t.id) : Promise.resolve([])]);
    const target = seriesTarget(episodes, rows);
    navigate(target.episode ? playPath(t.id, target.episode.id) : titlePath(t.id));
  } catch {
    navigate(titlePath(t.id));
  }
}
