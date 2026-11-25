import { useSyncExternalStore } from "react";
import type { Profile } from "./api";

const KEY = "kinoria.profile";
const listeners = new Set<() => void>();

function read(): Profile | null {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? "null");
    return v && typeof v.id === "number" && typeof v.name === "string" ? v : null;
  } catch {
    return null;
  }
}

let current = read();

export function setProfile(p: Profile | null) {
  current = p;
  try {
    if (p) localStorage.setItem(KEY, JSON.stringify(p));
    else localStorage.removeItem(KEY);
  } catch {
    /* stockage indisponible : le choix vaut pour la session */
  }
  listeners.forEach((l) => l());
}

export function useProfile() {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => current,
  );
}
