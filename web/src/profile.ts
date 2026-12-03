import { useSyncExternalStore } from "react";
import { api, type Profile } from "./api";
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

/**
 * Chooses the profile. The server keeps it for the session and applies the kids limit itself (ticket #154): it is told
 * first, so that the next pages already come with the right catalogue. sync: false when the server already knows it
 * (session restored, kids profile left with the password).
 */
export async function setProfile(p: Profile | null, { sync = true } = {}) {
  if (sync) await api.selectProfile(p?.id ?? 0).catch(() => {});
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
