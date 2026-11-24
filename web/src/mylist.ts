import { useEffect, useSyncExternalStore } from "react";
import { api } from "./api";
import { useProfile } from "./profile";

// Ma liste du profil courant, gardée en mémoire et synchronisée avec le serveur.
const listeners = new Set<() => void>();
let ids: number[] = [];
let loadedFor = 0;

function set(next: number[]) {
  ids = next;
  listeners.forEach((l) => l());
}

async function load(pid: number) {
  loadedFor = pid;
  set([]);
  try {
    const server = await api.myListIds(pid);
    if (loadedFor === pid) set(server);
  } catch {
    /* liste indisponible : vide jusqu'au prochain chargement */
  }
}

export function useMyList() {
  const profile = useProfile();
  const pid = profile?.id ?? 0;
  useEffect(() => {
    if (pid && pid !== loadedFor) void load(pid);
  }, [pid]);
  const list = useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => ids,
  );
  return {
    ids: list,
    has: (id: number) => list.includes(id),
    toggle: (id: number) => {
      if (!pid) return;
      const adding = !ids.includes(id);
      const before = ids;
      set(adding ? [id, ...ids] : ids.filter((x) => x !== id));
      api.setInList(pid, id, adding).catch(() => set(before));
    },
  };
}
