import { t } from "./i18n";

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
  logo?: string;
  cast?: string[];
  directors?: string[];
  trailer?: string;
  tmdbId?: string;
  new?: boolean;
  /** Qualités repérées parmi les versions : « 4k », « dv », « hdr », « atmos ». */
  quality?: string[];
}

export interface Episode {
  id: number;
  uuid: string;
  season: number;
  number: number;
  name: string;
  plot?: string;
  duration?: number;
  image?: string;
  airDate?: string;
  rating?: number;
  container: string;
}

/** « S1 · É3 » */
export const episodeCode = (e: Pick<Episode, "season" | "number">) => t("S{season} · É{number}", { season: e.season, number: e.number });

/** Une version d'un film (le fournisseur publie souvent le même film en plusieurs qualités). */
export interface Source {
  id: number;
  label: string;
  resolution?: string;
  hdr?: string;
  /** Son de la version (« Dolby TrueHD Atmos 7.1 »), si la fiche du fournisseur le donne. */
  audio?: string;
  flags?: string[];
  container: string;
  category?: string;
  bitrate?: number;
  default?: boolean;
}

export interface Tech {
  container: string;
  videoCodec?: string;
  width?: number;
  height?: number;
  hdr?: string;
  frameRate?: string;
  audioCodec?: string;
  channels?: number;
  audioProfile?: string;
  /** Toutes les pistes son déclarées par le fournisseur (la première est aussi décrite par audioCodec…). */
  audio?: { codec?: string; profile?: string; channels?: number; lang?: string; title?: string }[];
  bitrate?: number;
  duration?: number;
  resolution?: string;
  mode: "direct" | "remux" | "transcode";
}

export interface Profile {
  id: number;
  name: string;
  color: string;
  /** Langue de l'interface du profil ; vide : celle de l'appareil. */
  lang?: "" | "fr" | "en";
  /** Profil enfant : âge maximal des contenus (6, 10, 12 ou 16) ; absent : profil adulte. */
  maxAge?: number;
}

export interface Row {
  id: string;
  title: string;
  type?: "top10";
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

/** Valeur de filtre disponible (langue d'origine, décennie) et nombre de titres. */
export interface Facet {
  value: string;
  count: number;
}

/** Grille « Parcourir » : type, genre, langue d'origine (ISO 639-1), décennie (« 1990 ») et tri. */
export interface BrowseQuery {
  kind: Kind;
  genre?: string;
  lang?: string;
  decade?: string;
  quality?: string;
  sort?: string;
}

export interface HomeQuery {
  kind?: Kind;
  genre?: string;
  view?: "new";
}

export class HttpError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

/** Session expirée : l'application repasse sur l'écran de connexion. */
export const UNAUTHORIZED = "kinoria:unauthorized";

async function check(r: Response, path: string): Promise<Response> {
  if (r.ok) return r;
  if (r.status === 401 && !path.startsWith("/api/login") && !path.startsWith("/api/me")) {
    window.dispatchEvent(new Event(UNAUTHORIZED));
  }
  throw new HttpError(r.status, (await r.text()).trim() || `HTTP ${r.status}`);
}

async function send(method: string, path: string, body?: unknown): Promise<Response> {
  const r = await fetch(path, {
    method,
    headers: body !== undefined ? { "content-type": "application/json" } : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  return check(r, path);
}

async function get<T>(path: string, params: Record<string, string | undefined> = {}, signal?: AbortSignal): Promise<T> {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v) q.set(k, v);
  const qs = q.toString();
  const r = await check(await fetch(qs ? `${path}?${qs}` : path, { signal }), path);
  return r.json() as Promise<T>;
}

export interface User {
  id: number;
  username: string;
  isAdmin: boolean;
  createdAt: number;
  profiles?: number;
  rights?: Rights;
}

/** Droits d'un compte (sans effet pour un administrateur). */
export interface Rights {
  noMovies?: boolean;
  noSeries?: boolean;
  noLive?: boolean;
  maxStreams?: number;
  deniedCategories?: string[];
}

/** Catégorie du fournisseur et nombre de titres importés à la dernière synchronisation. */
export interface Category {
  name: string;
  count: number;
}

/** Catégories du fournisseur, par type (choix de l'import). */
export interface Categories {
  movies: Category[];
  series: Category[];
  live: Category[];
}

/** Chaîne de TV en direct (le logo se charge depuis /api/live/{id}/logo). */
export interface Channel {
  id: number;
  num?: number;
  name: string;
  logo?: boolean;
  archive?: boolean;
  now?: Slot; // émission en cours (guide des programmes)
  next?: Slot;
}

/** Émission du guide (dates en secondes Unix dans la liste des chaînes). */
export interface Slot {
  title: string;
  start: number;
  stop: number;
}

/** Ligne de la grille des programmes : une chaîne et ses émissions sur la période. */
export interface ScheduleRow extends Channel {
  programmes: Programme[];
}

/** Émission détaillée (dates ISO), pour le bandeau du lecteur. */
export interface Programme {
  title: string;
  start: string;
  stop: string;
  description?: string;
  category?: string;
}

export interface ChannelGroup {
  name: string;
  channels: Channel[];
}

export interface ServerSettings {
  xtreamUrl: string;
  xtreamUser: string;
  xtreamPasswordSet: boolean;
  xtreamUserAgent: string;
  maxStreams: number;
  excludeCategories: string[];
  versionRules: string;
  tmdbKeySet: boolean;
  tmdbLanguage: string;
  syncIntervalMinutes: number;
  excludeGenres: string[];
  guideUrl: string;
}

export interface SettingsInput {
  xtreamUrl: string;
  xtreamUser: string;
  xtreamPassword?: string | null;
  xtreamUserAgent: string;
  maxStreams: number;
  excludeCategories: string[];
  versionRules?: string;
  tmdbKey?: string | null;
  tmdbLanguage: string;
  syncIntervalMinutes: number;
  excludeGenres: string[];
  guideUrl?: string;
}

export interface AdminStatus {
  titles: { movie: number; series: number };
  sync: {
    running: boolean;
    phase?: string;
    started?: string;
    finished?: string;
    movies: number;
    series: number;
    channels?: number;
    excluded: number;
    error?: string;
    warnings?: string[];
  };
  trending: { at?: string; error?: string };
  enrich: { running: boolean; total: number; pending: number };
  sourceReady: boolean;
  tmdbReady: boolean;
  syncIntervalMin: number;
  account: { summary?: string; active?: number; max?: number; error?: string } | null;
  streams: { active: number; max: number };
  /** Transcodage matériel (GPU) : disponible, pilote retenu, ou raison de l'échec. */
  transcode?: { device?: string; available: boolean; message?: string; driver?: string };
  /** Application Kinoria TV embarquée dans l'image (null : absente). */
  tvApp: { size: number; built: string } | null;
  /** Relais du fournisseur depuis le démarrage : reprises, bascules, abandons et derniers événements. */
  relay?: RelayStats;
}

export interface RelayEvent {
  at: string;
  kind: "reprise" | "bascule" | "abandon" | "coupure";
  name?: string;
  other?: string;
  seconds?: number;
}

export interface RelayStats {
  resumes: number;
  fallbacks: number;
  giveUps: number;
  events: RelayEvent[];
}

export interface TestResult {
  ok: boolean;
  message: string;
}

/** Source (fournisseur), ticket #28 : la n° 1 est le compte des réglages du serveur. */
export interface ProviderSource {
  id: number;
  kind: "xtream" | "m3u";
  name: string;
  host: string;
  url?: string;
  username?: string;
  passwordSet: boolean;
  userAgent?: string;
  maxStreams?: number;
  enabled: boolean;
  primary: boolean;
  titles: number;
  channels: number;
  account?: string;
  error?: string;
}

export interface ProviderSourceInput {
  kind: "xtream" | "m3u";
  name: string;
  url: string;
  username: string;
  password: string;
  userAgent: string;
  maxStreams: number;
  enabled: boolean;
}

const json = async <T,>(p: Promise<Response>) => (await p).json() as Promise<T>;

/** Lecture en cours (tableau de bord). */
export interface Playing {
  id: string;
  user: string;
  what: string;
  device: string;
  address: string;
  since: string;
}

/** Lecture terminée (historique). */
export interface HistoryEntry {
  id: number;
  userId?: number;
  user: string;
  kind: "movie" | "series" | "live";
  titleId?: number;
  name: string;
  detail?: string;
  device?: string;
  startedAt: number;
  endedAt: number;
  seconds: number;
}

/** Titre ou chaîne parmi les plus regardés. */
export interface TopItem {
  kind: "movie" | "series" | "live";
  titleId?: number;
  name: string;
  plays: number;
  viewers: number;
  seconds: number;
}

/** Invitation vue par l'administrateur (le jeton n'est donné qu'à la création). */
export interface Invite {
  id: number;
  note?: string;
  createdAt: number;
  expiresAt: number;
  usedAt?: number;
  usedBy?: string;
}

export const auth = {
  inviteStatus: (token: string) => get<{ valid: boolean; expiresAt: number }>(`/api/invite/${encodeURIComponent(token)}`),
  redeemInvite: (token: string, username: string, password: string) =>
    json<User>(send("POST", `/api/invite/${encodeURIComponent(token)}`, { username, password })),
  setupNeeded: () => get<{ needed: boolean }>("/api/setup"),
  setup: (username: string, password: string) => json<User>(send("POST", "/api/setup", { username, password })),
  login: (username: string, password: string) => json<User>(send("POST", "/api/login", { username, password })),
  logout: () => send("POST", "/api/logout"),
  me: () => get<User>("/api/me"),
  changePassword: (current: string, next: string) => send("PUT", "/api/me/password", { current, new: next }),
};

export const admin = {
  status: () => get<AdminStatus>("/api/admin/status"),
  sync: () => send("POST", "/api/admin/sync"),
  settings: () => get<ServerSettings>("/api/admin/settings"),
  saveSettings: (s: SettingsInput) => json<ServerSettings>(send("PUT", "/api/admin/settings", s)),
  testTmdb: (key: string) => json<TestResult>(send("POST", "/api/admin/test/tmdb", { key })),
  sources: () => get<ProviderSource[]>("/api/admin/sources"),
  createSource: (s: ProviderSourceInput) => send("POST", "/api/admin/sources", s),
  updateSource: (id: number, s: ProviderSourceInput) => send("PUT", `/api/admin/sources/${id}`, s),
  deleteSource: (id: number) => send("DELETE", `/api/admin/sources/${id}`),
  moveSource: (id: number, delta: number) => send("POST", `/api/admin/sources/${id}/move`, { delta }),
  testSource: (s: ProviderSourceInput) => json<TestResult>(send("POST", "/api/admin/test/source", s)),
  testXtream: (url: string, user: string, password: string, userAgent: string) =>
    json<TestResult>(send("POST", "/api/admin/test/xtream", { url, user, password, userAgent })),
  categories: () => get<Categories>("/api/admin/categories"),
  previewCategories: (url: string, user: string, password: string, userAgent: string) =>
    json<Categories>(send("POST", "/api/admin/test/xtream/categories", { url, user, password, userAgent })),
  users: () => get<User[]>("/api/admin/users"),
  createUser: (username: string, password: string, isAdmin: boolean) =>
    json<User>(send("POST", "/api/admin/users", { username, password, isAdmin })),
  updateUser: (id: number, patch: { password?: string; isAdmin?: boolean; rights?: Rights }) => send("PUT", `/api/admin/users/${id}`, patch),
  deleteUser: (id: number) => send("DELETE", `/api/admin/users/${id}`),
  activity: () => get<Playing[]>("/api/admin/activity"),
  history: (user?: number) => get<HistoryEntry[]>("/api/admin/history", { user: user ? String(user) : undefined }),
  top: (days: number) => get<TopItem[]>("/api/admin/top", { days: String(days) }),
  stopActivity: (id: string) => send("DELETE", `/api/admin/activity/${encodeURIComponent(id)}`),
  invites: () => get<Invite[]>("/api/admin/invites"),
  createInvite: (note: string, days: number) => json<{ invite: Invite; token: string }>(send("POST", "/api/admin/invites", { note, days })),
  deleteInvite: (id: number) => send("DELETE", `/api/admin/invites/${id}`),
};

export const api = {
  home: (q: HomeQuery, signal?: AbortSignal) => get<Home>("/api/home", { ...q }, signal),
  genres: (kind: Kind, signal?: AbortSignal) => get<Genre[]>("/api/genres", { kind }, signal),
  browse: (q: BrowseQuery, offset: number, signal?: AbortSignal) =>
    get<{ items: Title[]; total: number; next: number }>("/api/browse", { ...q, offset: String(offset) }, signal),
  facets: (kind: Kind, genre: string | undefined, signal?: AbortSignal) =>
    get<{ languages: Facet[]; decades: Facet[]; qualities: Facet[] }>("/api/facets", { kind, genre }, signal),
  title: (id: number, signal?: AbortSignal) => get<Title>(`/api/titles/${id}`, {}, signal),
  titles: (ids: number[], signal?: AbortSignal) => get<Title[]>("/api/titles", { ids: ids.join(",") }, signal),
  similar: (id: number, signal?: AbortSignal) => get<Title[]>(`/api/titles/${id}/similar`, {}, signal),
  search: (q: string, signal?: AbortSignal) => get<Title[]>("/api/search", { q }, signal),
  /** Version du serveur (page « À propos »). */
  about: (signal?: AbortSignal) => get<{ version: string; commit?: string; built?: string }>("/api/about", {}, signal),
  /** Fiche technique ; query : source=… (version choisie), best=1 ou caps=… (version par défaut de l'appareil). */
  tech: (id: number, query: string, signal?: AbortSignal) => get<Tech>(`/api/titles/${id}/tech${query ? `?${query}` : ""}`, {}, signal),
  /** Versions d'un film ; query : best=1 (lecteur natif) ou caps=… (navigateur, voir capsParam). */
  sources: (id: number, query: string, signal?: AbortSignal) =>
    get<{ sources: Source[] }>(`/api/titles/${id}/sources${query ? `?${query}` : ""}`, {}, signal),
  episodes: (id: number, signal?: AbortSignal) => get<{ episodes: Episode[] }>(`/api/titles/${id}/episodes`, {}, signal),
  person: (name: string, signal?: AbortSignal) => get<Title[]>("/api/person", { name }, signal),
  profiles: () => get<Profile[]>("/api/profiles"),
  createProfile: async (name: string, lang: string, maxAge = 0) =>
    (await send("POST", "/api/profiles", { name, lang, maxAge })).json() as Promise<Profile>,
  updateProfile: async (id: number, name: string, lang: string, maxAge = 0) =>
    (await send("PUT", `/api/profiles/${id}`, { name, lang, maxAge })).json() as Promise<Profile>,
  /** Mot de passe du compte, pour quitter un profil enfant. */
  verifyPassword: (password: string) => send("POST", "/api/me/verify", { password }),
  deleteProfile: (id: number) => send("DELETE", `/api/profiles/${id}`),
  myList: (pid: number, signal?: AbortSignal) => get<Title[]>(`/api/profiles/${pid}/list`, {}, signal),
  myListIds: (pid: number) => get<number[]>(`/api/profiles/${pid}/list/ids`),
  live: (signal?: AbortSignal) => get<{ categories: ChannelGroup[] }>("/api/live", {}, signal),
  schedule: (list: { all: true } | { cat: string } | { fav: number }, from: number, hours: number, signal?: AbortSignal) =>
    get<{ from: number; to: number; channels: ScheduleRow[] }>(
      "/api/live/schedule",
      {
        ...("all" in list ? { all: "1" } : "cat" in list ? { cat: list.cat } : { fav: String(list.fav) }),
        from: String(from),
        hours: String(hours),
      },
      signal,
    ),
  channelGuide: (id: number, signal?: AbortSignal) => get<{ now?: Programme; next?: Programme }>(`/api/live/${id}/guide`, {}, signal),
  channelFavorites: (pid: number) => get<number[]>(`/api/profiles/${pid}/channels/favorites`),
  setChannelFavorite: (pid: number, id: number, fav: boolean) =>
    send(fav ? "PUT" : "DELETE", `/api/profiles/${pid}/channels/favorites/${id}`),
  setInList: (pid: number, id: number, inList: boolean) =>
    send(inList ? "PUT" : "DELETE", `/api/profiles/${pid}/list/${id}`),
  continueWatching: (pid: number, signal?: AbortSignal) => get<ResumeItem[]>(`/api/profiles/${pid}/continue`, {}, signal),
  /** Rangées « Parce que vous avez regardé… » du profil (recommandations TMDb limitées au catalogue). */
  recommendations: (pid: number, signal?: AbortSignal) =>
    get<{ because: Title; items: Title[] }[]>(`/api/profiles/${pid}/recommendations`, {}, signal),
  progress: (pid: number, id: number, signal?: AbortSignal) => get<Progress[]>(`/api/profiles/${pid}/progress/${id}`, {}, signal),
  forgetProgress: (pid: number, id: number) => send("DELETE", `/api/profiles/${pid}/progress/${id}`),
  watchedIds: (pid: number) => get<number[]>(`/api/profiles/${pid}/watched`),
  /** Marque vu (ou pas vu) un film, ou pour une série un épisode, une saison ou la série entière. */
  setWatched: (pid: number, id: number, watched: boolean, part: { episode?: number; season?: number } = {}) => {
    const q = part.episode ? `?episode=${part.episode}` : part.season !== undefined ? `?season=${part.season}` : "";
    return send(watched ? "PUT" : "DELETE", `/api/profiles/${pid}/watched/${id}${q}`);
  },
};

/** Position de lecture d'un profil dans un film, ou dans un épisode (episode = id de l'épisode). */
export interface Progress {
  titleId: number;
  episode?: string;
  position: number;
  duration: number;
  finished: boolean;
  updatedAt: number;
}

/** Vignette de « Reprendre » : le film ou l'épisode à lancer, et la position où reprendre. */
export interface ResumeItem {
  title: Title;
  episode?: Episode;
  position: number;
  duration: number;
}

/**
 * Enregistre une position de lecture. keepalive : la requête part même si la page se ferme (sortie du lecteur).
 * Les erreurs sont ignorées : la prochaine sauvegarde rattrape.
 */
export function saveProgress(pid: number, id: number, p: { episode?: number; position: number; duration: number }, keepalive = false) {
  void fetch(`/api/profiles/${pid}/progress/${id}`, {
    method: "PUT",
    keepalive,
    headers: { "content-type": "application/json" },
    body: JSON.stringify(p),
  }).catch(() => {});
}

const TMDB = "https://image.tmdb.org/t/p/";

/** Réduit une image TMDb à la taille utile ; les autres URL sont renvoyées telles quelles. */
export function img(url: string | undefined, size: "w300" | "w500" | "w780" | "w1280" | "original"): string | undefined {
  if (!url) return undefined;
  return url.startsWith(TMDB) ? TMDB + size + url.slice(url.indexOf("/", TMDB.length)) : url;
}

/**
 * Taille des grandes images de bannière : 1280 px suffisent jusqu'à un écran de 1920 px (TV comprise) ; l'original
 * (jusqu'à 3840 px et plusieurs Mo) seulement pour les très grands écrans.
 */
export const heroSize = (): "w1280" | "original" => (window.innerWidth * (window.devicePixelRatio || 1) > 1920 ? "original" : "w1280");

export function genresOf(t: Title): string[] {
  return (t.genres ?? "").split(",").filter(Boolean);
}
