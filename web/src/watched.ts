import { useEffect, useSyncExternalStore } from "react";
import { api } from "./api";
import { useProfile } from "./profile";

// Titres vus par le profil courant (marqueurs des vignettes), gardés en mémoire. Rechargés au changement de profil et
// à chaque retour sur une page de catalogue : un film fini dans le lecteur y apparaît sans rechargement de la page.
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
    /* indisponible : les marqueurs reviendront au prochain chargement */
  }
}

/** refresh : relit la liste au montage (pages de catalogue, fiche). */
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
