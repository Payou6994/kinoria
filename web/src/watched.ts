import { useEffect, useSyncExternalStore } from "react";
import { api } from "./api";
import { useProfile } from "./profile";

// Titles watched by the current profile (tile markers), kept in memory. Reloaded on profile change and
// on each return to a catalogue page: a movie finished in the player shows up there without reloading the page.
const listeners = new Set<() => void>();
let ids: number[] = [];
let loadedFor = 0;

function set(next: number[]) {
  ids = next;
  listeners.forEach((l) => l());
}

export async function reloadWatched(pid = loadedFor) {
  if (!pid) return;
  if (pid !== loadedFor) set([]);
  loadedFor = pid;
  try {
    const server = await api.watchedIds(pid);
    if (loadedFor === pid) set(server);
  } catch {
    /* unavailable: the markers will come back on the next load */
  }
}

/** refresh: re-reads the list on mount (catalogue pages, details page). */
export function useWatched(refresh = false) {
  const pid = useProfile()?.id ?? 0;
  useEffect(() => {
    if (pid && (refresh || pid !== loadedFor)) void reloadWatched(pid);
  }, [pid, refresh]);
  const list = useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => ids,
  );
  return { ids: list, has: (id: number) => list.includes(id) };
}
