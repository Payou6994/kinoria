import { useSyncExternalStore } from "react";
import { en } from "./i18n/en";

/**
 * Interface translation (French, English).
 *
 * The French text is the key: t("Reprendre la lecture") returns the English sentence from the dictionary (i18n/en), or
 * the French as is if the language is French or the translation is missing. Variables in braces:
 * t("Saison {n}", { n: 2 }). Plurals: tn(n, "{n} épisode", "{n} épisodes").
 *
 * Language: the profile's (profile settings), otherwise the device's (sign-in, wizard). It is sent to the
 * server (Accept-Language header of /api calls), which translates its error messages. Check: npm run i18n.
 */
export type Lang = "fr" | "en";

export const LANGS: { id: Lang; name: string }[] = [
  { id: "fr", name: "Français" },
  { id: "en", name: "English" },
];

/** Device language: French if the browser prefers it, English otherwise. */
export function deviceLang(): Lang {
  const prefs = navigator.languages?.length ? navigator.languages : [navigator.language];
  for (const l of prefs) {
    const base = (l || "").toLowerCase().slice(0, 2);
    if (base === "fr" || base === "en") return base;
  }
  return "en";
}

function storedProfileLang(): Lang | undefined {
  try {
    const p = JSON.parse(localStorage.getItem("kinoria.profile") ?? "null") as { lang?: string } | null;
    return p?.lang === "fr" || p?.lang === "en" ? p.lang : undefined;
  } catch {
    return undefined;
  }
}


let lang: Lang = storedProfileLang() ?? deviceLang();
const listeners = new Set<() => void>();
document.documentElement.lang = lang;

export function currentLang(): Lang {
  return lang;
}

/** Changes the interface language (profile choice, profile settings): the whole interface is redrawn. */
export function setLang(l: Lang | "" | undefined) {
  const next: Lang = l === "fr" || l === "en" ? l : deviceLang();
  if (next === lang) return;
  lang = next;
  document.documentElement.lang = lang;
  listeners.forEach((f) => f());
}

export function useLang(): Lang {
  return useSyncExternalStore(
    (f) => {
      listeners.add(f);
      return () => listeners.delete(f);
    },
    () => lang,
  );
}

/** Interface text in the current language (see the top of the file). */
export function t(fr: string, vars?: Record<string, string | number>): string {
  const s = lang === "en" ? (en[fr] ?? fr) : fr;
  return vars ? s.replace(/\{(\w+)\}/g, (m, k: string) => (k in vars ? String(vars[k]) : m)) : s;
}

/** Singular (n = 1, or 0 in French) or plural text, {n} replaced by the number. */
export function tn(n: number, one: string, many: string, vars?: Record<string, string | number>): string {
  const singular = lang === "fr" ? Math.abs(n) < 2 : Math.abs(n) === 1;
  return t(singular ? one : many, { n: n.toLocaleString(locale()), ...vars });
}

/**
 * Readable text of a failure: the server's message when it gave one, otherwise a sentence in the
 * interface language rather than the browser's « TypeError: Failed to fetch ».
 */
export function errorText(e: unknown): string {
  // Network failure, or a proxy / gateway answering for a stopped server (« HTTP 502 » without a message of Kinoria).
  if (e instanceof TypeError || (e instanceof Error && /^HTTP 50[234]$/.test(e.message)))
    return t("Le serveur Kinoria ne répond pas. Vérifiez la connexion et réessayez.");
  if (e instanceof Error && e.message) return e.message;
  return t("Une erreur est survenue.");
}

/** TMDb rating with the interface's decimal separator (« 8,7 » in French). */
export function formatRating(r: number): string {
  return r.toLocaleString(locale(), { minimumFractionDigits: 1, maximumFractionDigits: 1 });
}

/** Locale for dates and numbers (fr-FR, en-GB: day before month, 24-hour clock). */
export function locale(): string {
  return lang === "fr" ? "fr-FR" : "en-GB";
}

/** kb/s as a Mb/s figure with at most one decimal, in the interface locale. */
export function mbps(kbps: number): string {
  return (kbps / 1000).toLocaleString(locale(), { maximumFractionDigits: 1 });
}

// /api calls: the interface language goes with every request, for the server's messages. The current profile is kept
// by the server in the session.
const nativeFetch = window.fetch.bind(window);
window.fetch = (input: RequestInfo | URL, init?: RequestInit) => {
  const url = typeof input === "string" ? input : input instanceof URL ? input.pathname : input.url;
  if (url.startsWith("/api/") || url.startsWith(`${location.origin}/api/`)) {
    const headers = new Headers(init?.headers ?? (input instanceof Request ? input.headers : undefined));
    headers.set("Accept-Language", lang);
    return nativeFetch(input, { ...init, headers });
  }
  return nativeFetch(input, init);
};
