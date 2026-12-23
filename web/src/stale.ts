/**
 * A page left open while the server was updated asks for scripts that are gone (« vite:preloadError »): it is loaded
 * again, once. A second failure within a minute is something else (network, broken build): the error is shown instead.
 */
const KEY = "kinoria.reloaded";

export function mayReload(store: Pick<Storage, "getItem" | "setItem">, now: number): boolean {
  try {
    if (now - Number(store.getItem(KEY) ?? -Infinity) < 60_000) return false;
    store.setItem(KEY, String(now));
    return true;
  } catch {
    return false; // storage off: nothing would stop a loop
  }
}
