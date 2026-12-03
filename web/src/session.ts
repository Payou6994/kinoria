import { useEffect, useSyncExternalStore } from "react";
import { auth, UNAUTHORIZED, type User } from "./api";
import { setProfile } from "./profile";

export type Session =
  | { state: "loading" }
  | { state: "setup" }
  | { state: "login" }
  | { state: "ready"; user: User }
  | { state: "error"; message: string };

const listeners = new Set<() => void>();
let current: Session = { state: "loading" };

function set(s: Session) {
  current = s;
  listeners.forEach((l) => l());
}

export async function refreshSession() {
  try {
    set({ state: "ready", user: await auth.me() });
  } catch {
    try {
      const { needed } = await auth.setupNeeded();
      set({ state: needed ? "setup" : "login" });
    } catch (e) {
      set({ state: "error", message: String(e) });
    }
  }
}

export function signedIn(user: User) {
  set({ state: "ready", user });
}

export async function signOut() {
  await auth.logout().catch(() => {});
  void setProfile(null, { sync: false }); // the session is gone with the sign-out
  set({ state: "login" });
}

export function useSession(): Session {
  useEffect(() => {
    if (current.state === "loading") void refreshSession();
    const expired = () => current.state === "ready" && set({ state: "login" });
    window.addEventListener(UNAUTHORIZED, expired);
    return () => window.removeEventListener(UNAUTHORIZED, expired);
  }, []);
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => current,
  );
}
