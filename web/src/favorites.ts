import { useEffect, useSyncExternalStore } from "react";
import { api } from "./api";
import { useProfile } from "./profile";

// Chaînes favorites du profil courant, gardées en mémoire et synchronisées avec le serveur (comme Ma liste).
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
    const server = await api.channelFavorites(pid);
    if (loadedFor === pid) set(server);
  } catch {
    /* favoris indisponibles : vides jusqu'au prochain chargement */
  }
}

export function useChannelFavorites() {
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
      api.setChannelFavorite(pid, id, adding).catch(() => set(before));
    },
  };
}
