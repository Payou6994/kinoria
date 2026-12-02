import { useSyncExternalStore } from "react";
import type { Profile } from "./api";
import { setLang } from "./i18n";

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
    /* storage unavailable: the choice holds for the session */
  }
  listeners.forEach((l) => l());
  // Profile language (empty: the device's); without a profile, the device's.
  setLang(p?.lang);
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
