import { useSyncExternalStore } from "react";
import { en } from "./i18n/en";

/**
 * Traduction de l'interface (français, anglais).
 *
 * Le texte français sert de clé : t("Reprendre la lecture") rend la phrase anglaise du dictionnaire (i18n/en), ou le
 * français tel quel si la langue est le français ou si la traduction manque. Variables entre accolades :
 * t("Saison {n}", { n: 2 }). Pluriels : tn(n, "{n} épisode", "{n} épisodes").
 *
 * Langue : celle du profil (fiche du profil), sinon celle de l'appareil (connexion, assistant). Elle est envoyée au
 * serveur (en-tête Accept-Language des appels /api), qui traduit ses messages d'erreur. Contrôle : npm run i18n.
 */
export type Lang = "fr" | "en";

export const LANGS: { id: Lang; name: string }[] = [
  { id: "fr", name: "Français" },
  { id: "en", name: "English" },
];

/** Langue de l'appareil : français si le navigateur le préfère, anglais sinon. */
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

function storedProfileId(): number | undefined {
  try {
    const p = JSON.parse(localStorage.getItem("kinoria.profile") ?? "null") as { id?: number } | null;
    return typeof p?.id === "number" ? p.id : undefined;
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

/** Change la langue de l'interface (choix d'un profil, fiche du profil) : toute l'interface est redessinée. */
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

/** Texte de l'interface dans la langue courante (voir en tête du fichier). */
export function t(fr: string, vars?: Record<string, string | number>): string {
  const s = lang === "en" ? (en[fr] ?? fr) : fr;
  return vars ? s.replace(/\{(\w+)\}/g, (m, k: string) => (k in vars ? String(vars[k]) : m)) : s;
}

/** Texte au singulier (n = 1, ou 0 en français) ou au pluriel, {n} remplacé par le nombre. */
export function tn(n: number, one: string, many: string, vars?: Record<string, string | number>): string {
  const singular = lang === "fr" ? Math.abs(n) < 2 : Math.abs(n) === 1;
  return t(singular ? one : many, { n: n.toLocaleString(locale()), ...vars });
}

/** Paramètre régional des dates et nombres (fr-FR, en-GB : jour avant mois, heures sur 24). */
export function locale(): string {
  return lang === "fr" ? "fr-FR" : "en-GB";
}

// Appels /api : la langue de l'interface part avec chaque requête, pour les messages du serveur, ainsi que le profil en
// cours (X-Kinoria-Profile : catalogue limité d'un profil enfant, ticket #22).
const nativeFetch = window.fetch.bind(window);
window.fetch = (input: RequestInfo | URL, init?: RequestInit) => {
  const url = typeof input === "string" ? input : input instanceof URL ? input.pathname : input.url;
  if (url.startsWith("/api/") || url.startsWith(`${location.origin}/api/`)) {
    const headers = new Headers(init?.headers ?? (input instanceof Request ? input.headers : undefined));
    headers.set("Accept-Language", lang);
    const pid = storedProfileId();
    if (pid) headers.set("X-Kinoria-Profile", String(pid));
    return nativeFetch(input, { ...init, headers });
  }
  return nativeFetch(input, init);
};
