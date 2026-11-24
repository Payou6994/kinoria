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

async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
  const r = await fetch(path, { signal });
  if (!r.ok) throw new Error(`${path} : HTTP ${r.status}`);
  return r.json() as Promise<T>;
}

export const api = {
  home: (kind?: Kind, signal?: AbortSignal) =>
    get<Home>(kind ? `/api/home?kind=${kind}` : "/api/home", signal),
  search: (q: string, signal?: AbortSignal) =>
    get<Title[]>(`/api/search?q=${encodeURIComponent(q)}`, signal),
};
