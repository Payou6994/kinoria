export type Kind = "movie" | "series";

export interface Title {
  id: number;
  kind: Kind;
  uuid: string;
  name: string;
  year?: number;
  description?: string;
  genres?: string;
  rating?: number;
  poster?: string;
  backdrop?: string;
  tmdbId?: string;
}

export interface Row {
  id: string;
  title: string;
  items: Title[];
}

export interface Home {
  featured: Title | null;
  rows: Row[];
}

export interface Genre {
  name: string;
  count: number;
}

export interface HomeQuery {
  kind?: Kind;
  genre?: string;
  view?: "new";
}

async function get<T>(path: string, params: Record<string, string | undefined> = {}, signal?: AbortSignal): Promise<T> {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v) q.set(k, v);
  const qs = q.toString();
  const r = await fetch(qs ? `${path}?${qs}` : path, { signal });
  if (!r.ok) throw new Error(`${path} : HTTP ${r.status}`);
  return r.json() as Promise<T>;
}

export const api = {
  home: (q: HomeQuery, signal?: AbortSignal) => get<Home>("/api/home", { ...q }, signal),
  genres: (kind: Kind, signal?: AbortSignal) => get<Genre[]>("/api/genres", { kind }, signal),
  title: (id: number, signal?: AbortSignal) => get<Title>(`/api/titles/${id}`, {}, signal),
  titles: (ids: number[], signal?: AbortSignal) => get<Title[]>("/api/titles", { ids: ids.join(",") }, signal),
  similar: (id: number, signal?: AbortSignal) => get<Title[]>(`/api/titles/${id}/similar`, {}, signal),
  search: (q: string, signal?: AbortSignal) => get<Title[]>("/api/search", { q }, signal),
};

const TMDB = "https://image.tmdb.org/t/p/";

/** Réduit une image TMDb à la taille utile ; les autres URL sont renvoyées telles quelles. */
export function img(url: string | undefined, size: "w300" | "w500" | "w780" | "w1280" | "original"): string | undefined {
  if (!url) return undefined;
  return url.startsWith(TMDB) ? TMDB + size + url.slice(url.indexOf("/", TMDB.length)) : url;
}

export function genresOf(t: Title): string[] {
  return (t.genres ?? "").split(",").filter(Boolean);
}
