import { useCallback, useEffect, useState } from "react";
import { api, type Episode, type Progress, type Title } from "./api";
import { playPath, titlePath } from "./paths";
import { navigate } from "./router";
import { useProfile } from "./profile";

/** En dessous de cette position (secondes), la lecture n'a pas vraiment commencé : on repart du début. */
export const MIN_RESUME = 30;

/** Positions du profil courant dans un titre (film ou épisodes d'une série), rechargées à chaque ouverture ; reload
 * les relit après un changement (marqué vu / pas vu). */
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

/** Position de reprise d'une ligne de progression (0 : depuis le début). Quelques secondes de recul pour se resituer. */
export function resumeAt(p?: Progress): number {
  if (!p || p.finished || p.position < MIN_RESUME) return 0;
  return Math.max(0, p.position - 5);
}

/** Part déjà regardée (0 à 1), pour les barres de progression. */
export function watched(p?: { position: number; duration: number; finished?: boolean }): number {
  if (!p) return 0;
  if (p.finished) return 1;
  if (!p.duration || p.position < MIN_RESUME) return 0;
  return Math.min(1, p.position / p.duration);
}

/**
 * Ce que lance le bouton principal d'une série : l'épisode en cours s'il n'est pas fini, sinon le suivant, sinon le
 * premier. resume vaut vrai quand on reprend en cours d'épisode.
 */
export function seriesTarget(episodes: Episode[], rows: Progress[]): { episode?: Episode; resume: boolean } {
  const last = rows[0];
  const i = last ? episodes.findIndex((e) => String(e.id) === last.episode) : -1;
  if (i < 0) return { episode: episodes[0], resume: false };
  if (!last.finished) return { episode: episodes[i], resume: last.position >= MIN_RESUME };
  return { episode: episodes[i + 1] ?? episodes[0], resume: false };
}

/**
 * Lance un titre depuis une bannière ou un aperçu : un film directement ; une série à l'épisode en cours (sinon le
 * suivant, sinon le premier), comme le bouton de sa fiche. En cas d'échec, la fiche s'ouvre.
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
