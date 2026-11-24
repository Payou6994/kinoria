import { useEffect, useSyncExternalStore } from "react";

const listeners = new Set<() => void>();
const notify = () => listeners.forEach((l) => l());
const here = () => location.pathname + location.search;

// Position de défilement par page, restaurée au retour arrière.
const scrolls = new Map<string, number>();
history.scrollRestoration = "manual";
window.addEventListener("popstate", () => {
  notify();
  const y = scrolls.get(here()) ?? 0;
  requestAnimationFrame(() => requestAnimationFrame(() => window.scrollTo({ top: y })));
});

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

export function useLocation() {
  const href = useSyncExternalStore(subscribe, () => location.pathname + location.search);
  const url = new URL(href, location.origin);
  return { path: url.pathname, params: url.searchParams };
}

export function navigate(to: string, opts: { replace?: boolean; keepScroll?: boolean } = {}) {
  if (to === here()) return;
  scrolls.set(here(), window.scrollY);
  if (opts.replace) history.replaceState(null, "", to);
  else history.pushState(null, "", to);
  if (!opts.keepScroll) window.scrollTo({ top: 0 });
  notify();
}

/** Ajoute, modifie ou retire des paramètres de l'URL courante sans changer de page. */
export function setParams(p: Record<string, string | null>, opts: { replace?: boolean } = {}) {
  const u = new URL(location.href);
  for (const [k, v] of Object.entries(p)) {
    if (v === null) u.searchParams.delete(k);
    else u.searchParams.set(k, v);
  }
  navigate(u.pathname + u.search, { ...opts, keepScroll: true });
}

export function useEscape(fn: () => void) {
  useEffect(() => {
    const k = (e: KeyboardEvent) => e.key === "Escape" && fn();
    window.addEventListener("keydown", k);
    return () => window.removeEventListener("keydown", k);
  }, [fn]);
}
