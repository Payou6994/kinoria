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
  /** Qualities found among the versions: "4k", "dv", "hdr", "atmos". */
  quality?: string[];
  /** Runtime in seconds, when the catalogue knows it. */
  duration?: number;
  /** TMDb collection (saga) of a movie. */
  collectionId?: number;
  collection?: string;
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

/** "S1 · É3" */
export const episodeCode = (e: Pick<Episode, "season" | "number">) => t("S{season} · É{number}", { season: e.season, number: e.number });

/** One version of a movie (the provider often publishes the same movie in several qualities). */
export interface Source {
  id: number;
  label: string;
  resolution?: string;
  hdr?: string;
  /** Audio of the version ("Dolby TrueHD Atmos 7.1"), if the provider's info gives it. */
  audio?: string;
  flags?: string[];
  container: string;
  category?: string;
  bitrate?: number;
  /** What the checked file says against its name. Absent until the header was probed. */
  verdict?: ("4k-ok" | "hdr-ok" | "fake-4k" | "no-hdr" | "low-bitrate")[];
  /** Bitrate computed from the probed file size (kb/s). */
  measuredBitrate?: number;
  default?: boolean;
}

export interface Tech {
  container: string;
  videoCodec?: string;
  width?: number;
  height?: number;
  hdr?: string;
  /** Dolby Vision profile read from the file (5, 7, 8); absent if unknown. */
  dvProfile?: number;
  frameRate?: string;
  audioCodec?: string;
  channels?: number;
  audioProfile?: string;
  /** All audio tracks declared by the provider (the first one is also described by audioCodec…). */
  audio?: { codec?: string; profile?: string; channels?: number; lang?: string; title?: string }[];
  bitrate?: number;
  duration?: number;
  resolution?: string;
  /** Unix time (s) of the header probe; absent when the file was not checked. */
  checked?: number;
  /** Bitrate computed from the probed file size (kb/s). */
  measuredBitrate?: number;
  /** HDR announced by the provider but absent from the file. */
  claimedHdr?: string;
  mode: "direct" | "remux" | "transcode";
}

export interface Profile {
  id: number;
  name: string;
  color: string;
  /** Interface language of the profile; empty: the device's. */
  lang?: "" | "fr" | "en";
  /** Kids profile: maximum content age (6, 10, 12 or 16); absent: adult profile. */
  maxAge?: number;
}

/** A movie saga: TMDb's name, overview and images, and the films of it in the catalogue, in order. */
export interface Collection {
  id: number;
  name: string;
  overview?: string;
  poster?: string;
  backdrop?: string;
  titles: Title[];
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

/** Available filter value (original language, decade) and number of titles. */
export interface Facet {
  value: string;
  count: number;
}

/** "Browse" grid: type, genre, original language (ISO 639-1), decade ("1990") and sort. */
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

/** Session expired: the application goes back to the sign-in screen. */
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
  /** Profile chosen in this session, kept by the server. */
  profile?: number;
}

/** Account permissions (no effect for an administrator). */
export interface Rights {
  noMovies?: boolean;
  noSeries?: boolean;
  noLive?: boolean;
  maxStreams?: number;
  deniedCategories?: string[];
}

/** Provider category and number of titles imported at the last sync. */
export interface Category {
  name: string;
  count: number;
}

/** Provider categories, by type (import selection). */
export interface Categories {
  movies: Category[];
  series: Category[];
  live: Category[];
}

/** Live TV channel (the logo is loaded from /api/live/{id}/logo). */
export interface Channel {
  id: number;
  num?: number;
  name: string;
  logo?: boolean;
  archive?: boolean;
  now?: Slot; // programme currently on air (programme guide)
  next?: Slot;
}

/** Guide programme (dates in Unix seconds in the channel list). */
export interface Slot {
  title: string;
  start: number;
  stop: number;
}

/** Row of the programme grid: a channel and its programmes over the period. */
export interface ScheduleRow extends Channel {
  programmes: Programme[];
}

/** Detailed programme (ISO dates), for the player's banner. */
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
    /** A deletion was suspended (provider outage suspected): the administrator may confirm it. */
    purgeHeld?: boolean;
  };
  trending: { at?: string; error?: string };
  enrich: { running: boolean; total: number; pending: number };
  sourceReady: boolean;
  tmdbReady: boolean;
  syncIntervalMin: number;
  account: { summary?: string; active?: number; max?: number; error?: string } | null;
  streams: { active: number; max: number };
  /** Hardware transcoding (GPU): available, selected driver, or reason for failure. */
  transcode?: { device?: string; available: boolean; message?: string; driver?: string };
  /** Kinoria TV application embedded in the image (null: absent). */
  tvApp: { size: number; built: string } | null;
  /** Provider relay since startup: retries, failovers, give-ups and latest events. */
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

/** Source (provider): no. 1 is the account from the server settings. */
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

/** Playback in progress (dashboard). */
/** Credits learned ahead: the administrator's bounds. */
export interface CreditsSettings {
  enabled: boolean;
  /** Hours it may run, from `from` to `to` (0 to 24: always). */
  from: number;
  to: number;
  /** Gigabytes a day, 0: no limit. */
  budgetGB: number;
}

/** Credits learned ahead: what it does. */
export interface CreditsStatus {
  settings: CreditsSettings;
  current?: string;
  since?: string;
  /** Bytes downloaded today. */
  used: number;
  /** The settings let it run now. */
  allowed: boolean;
  queued: { id: number; name: string }[];
  learned: {
    id: number;
    name: string;
    season: number;
    chaptered: boolean;
    episodes: number;
    intro: number;
    credits: number;
    learnedAt: string;
  }[];
  /** What is known of the episodes already played or learned. */
  census?: {
    /** Episodes with markers, by source. */
    markers: Record<string, number>;
    seasonsLearned: number;
    seasonsChaptered: number;
    /** Episodes measured, by container ("mkv" or "other"). */
    heard: Record<string, number>;
    heardSeconds: number;
  };
}

export interface Playing {
  id: string;
  user: string;
  what: string;
  device: string;
  address: string;
  since: string;
}

/** Finished playback (history). */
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

/** Title or channel among the most watched. */
export interface TopItem {
  kind: "movie" | "series" | "live";
  titleId?: number;
  name: string;
  plays: number;
  viewers: number;
  seconds: number;
}

/** Invitation as seen by the administrator (the token is only given at creation). */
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
  /** App passwords of the account's profiles, for third-party players. */
  appPasswords: () => get<{ profileId: number; createdAt: number }[]>("/api/me/app-passwords"),
  /** New app password of a profile: returned only now. */
  createAppPassword: (profileId: number) => json<{ password: string }>(send("POST", `/api/me/app-passwords/${profileId}`)),
  deleteAppPassword: (profileId: number) => send("DELETE", `/api/me/app-passwords/${profileId}`),
};

export const admin = {
  status: () => get<AdminStatus>("/api/admin/status"),
  /** purge: confirm the deletion the previous sync suspended. */
  sync: (purge = false) => send("POST", purge ? "/api/admin/sync?purge=1" : "/api/admin/sync"),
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
  credits: () => get<CreditsStatus>("/api/admin/credits"),
  saveCreditsSettings: (c: CreditsSettings) => json<CreditsSettings>(send("PUT", "/api/admin/credits/settings", c)),
  learnCreditsNow: (id: number) => send("POST", `/api/admin/credits/${id}`),
  forgetCredits: (id: number) => send("DELETE", `/api/admin/credits/${id}`),
  invites: () => get<Invite[]>("/api/admin/invites"),
  createInvite: (note: string, days: number) => json<{ invite: Invite; token: string }>(send("POST", "/api/admin/invites", { note, days })),
  deleteInvite: (id: number) => send("DELETE", `/api/admin/invites/${id}`),
};

/** A test pattern bundled with Kinoria (#288). */
export type PatternInfo = {
  id: string;
  group: "sound" | "picture" | "motion";
  title: string;
  chip: string;
  detail: string;
  look: string;
  container: string;
  duration: number;
  width: number;
  height: number;
  resolution: string;
  hdr?: string;
  frameRate?: string;
  audio?: string;
  channels?: number;
  notOnPhone?: boolean;
};

export const api = {
  /** Bundled test patterns, in display order. */
  patterns: (signal?: AbortSignal) => get<PatternInfo[]>("/api/patterns", {}, signal),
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
  /** Server version ("About" page). */
  about: (signal?: AbortSignal) => get<{ version: string; commit?: string; built?: string }>("/api/about", {}, signal),
  /** Android app this server carries: offered to older apps; 404 when the image has none. */
  tvApp: (signal?: AbortSignal) => get<{ version: string; code: number; size: number }>("/api/apps/tv", {}, signal),
  /** Technical info; query: source=… (chosen version), best=1 or caps=… (device's default version). */
  tech: (id: number, query: string, signal?: AbortSignal) => get<Tech>(`/api/titles/${id}/tech${query ? `?${query}` : ""}`, {}, signal),
  /** Versions of a movie; query: best=1 (native player) or caps=… (browser, see capsParam). */
  sources: (id: number, query: string, signal?: AbortSignal) =>
    get<{ sources: Source[] }>(`/api/titles/${id}/sources${query ? `?${query}` : ""}`, {}, signal),
  episodes: (id: number, signal?: AbortSignal) => get<{ episodes: Episode[] }>(`/api/titles/${id}/episodes`, {}, signal),
  person: (name: string, signal?: AbortSignal) => get<Title[]>("/api/person", { name }, signal),
  collection: (id: number, signal?: AbortSignal) => get<Collection>(`/api/collections/${id}`, {}, signal),
  profiles: () => get<Profile[]>("/api/profiles"),
  createProfile: async (name: string, lang: string, maxAge = 0) =>
    (await send("POST", "/api/profiles", { name, lang, maxAge })).json() as Promise<Profile>,
  updateProfile: async (id: number, name: string, lang: string, maxAge = 0) =>
    (await send("PUT", `/api/profiles/${id}`, { name, lang, maxAge })).json() as Promise<Profile>,
  /** Account password, to leave a kids profile. */
  verifyPassword: (password: string) => send("POST", "/api/me/verify", { password }),
  /** Profile of this session (0: none); leaving a kids profile needs the account password. */
  selectProfile: (id: number, password?: string) => send("PUT", "/api/me/profile", { id, password }),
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
  /**
   * Channel this profile stopped watching on another device, when and during which programme (ticket #231); null
   * when there is nothing to resume.
   */
  liveResume: async (pid: number, signal?: AbortSignal) => {
    const r = await check(await fetch(`/api/profiles/${pid}/live-resume`, { signal }), "/api/profiles");
    return r.status === 204 ? null : ((await r.json()) as { channel: Channel; at: number; programme: Programme });
  },
  /** at (Unix seconds): the programme airing then, for a programme replayed from the archive (ticket #228). */
  channelGuide: (id: number, signal?: AbortSignal, at?: number) =>
    get<{ now?: Programme; next?: Programme }>(`/api/live/${id}/guide`, { at: at ? String(at) : undefined }, signal),
  channelFavorites: (pid: number) => get<number[]>(`/api/profiles/${pid}/channels/favorites`),
  setChannelFavorite: (pid: number, id: number, fav: boolean) =>
    send(fav ? "PUT" : "DELETE", `/api/profiles/${pid}/channels/favorites/${id}`),
  setInList: (pid: number, id: number, inList: boolean) =>
    send(inList ? "PUT" : "DELETE", `/api/profiles/${pid}/list/${id}`),
  continueWatching: (pid: number, signal?: AbortSignal) => get<ResumeItem[]>(`/api/profiles/${pid}/continue`, {}, signal),
  /** "New episodes" row: followed series the provider added episodes to (ticket #289). */
  newEpisodes: (pid: number, signal?: AbortSignal) => get<NewEpisodeItem[]>(`/api/profiles/${pid}/new-episodes`, {}, signal),
  /** "Because you watched…" rows of the profile (TMDb recommendations limited to the catalogue). */
  recommendations: (pid: number, signal?: AbortSignal) =>
    get<{ because: Title; items: Title[] }[]>(`/api/profiles/${pid}/recommendations`, {}, signal),
  progress: (pid: number, id: number, signal?: AbortSignal) => get<Progress[]>(`/api/profiles/${pid}/progress/${id}`, {}, signal),
  forgetProgress: (pid: number, id: number) => send("DELETE", `/api/profiles/${pid}/progress/${id}`),
  watchedIds: (pid: number) => get<number[]>(`/api/profiles/${pid}/watched`),
  /** Marks a movie as watched (or not), or for a series an episode, a season or the whole series. */
  setWatched: (pid: number, id: number, watched: boolean, part: { episode?: number; season?: number } = {}) => {
    const q = part.episode ? `?episode=${part.episode}` : part.season !== undefined ? `?season=${part.season}` : "";
    return send(watched ? "PUT" : "DELETE", `/api/profiles/${pid}/watched/${id}${q}`);
  },
};

/** Playback position of a profile in a movie, or in an episode (episode = episode id). */
export interface Progress {
  titleId: number;
  episode?: string;
  position: number;
  duration: number;
  finished: boolean;
  updatedAt: number;
}

/** "Continue watching" tile: the movie or episode to start, and the position to resume from. */
export interface ResumeItem {
  title: Title;
  episode?: Episode;
  position: number;
  duration: number;
}

/** "New episodes" tile: the first new episode of a followed series, and how many are new (ticket #289). */
export interface NewEpisodeItem {
  title: Title;
  episode: Episode;
  count: number;
  /** When the most recent was found (milliseconds). */
  foundAt: number;
}

/**
 * Saves a playback position. keepalive: the request goes out even if the page closes (leaving the player).
 * Errors are ignored: the next save catches up.
 */
/** What the viewer did around an episode's credits (ticket #273): several viewings agreeing correct its markers. */
export interface CreditsEvent {
  title: number;
  /** The episode's file (the version played): its markers' key. */
  uuid: string;
  season: number;
  kind: "leave" | "seek" | "skip-intro" | "skip-credits";
  at: number;
  target: number;
  duration: number;
}

export function sendCreditsEvent(pid: number, e: CreditsEvent, keepalive = false) {
  void fetch(`/api/profiles/${pid}/credits-events`, {
    method: "POST",
    keepalive,
    headers: { "content-type": "application/json" },
    body: JSON.stringify(e),
  }).catch(() => {});
}

export function saveProgress(pid: number, id: number, p: { episode?: number; position: number; duration: number }, keepalive = false) {
  void fetch(`/api/profiles/${pid}/progress/${id}`, {
    method: "PUT",
    keepalive,
    headers: { "content-type": "application/json" },
    body: JSON.stringify(p),
  }).catch(() => {});
}

const TMDB = "https://image.tmdb.org/t/p/";

/** Shrinks a TMDb image to the useful size; other URLs are returned unchanged. */
export function img(url: string | undefined, size: "w300" | "w500" | "w780" | "w1280" | "original"): string | undefined {
  if (!url) return undefined;
  return url.startsWith(TMDB) ? TMDB + size + url.slice(url.indexOf("/", TMDB.length)) : url;
}

/**
 * Size of large banner images: 1280 px is enough up to a 1920 px screen (TV included); the original
 * (up to 3840 px and several MB) only for very large screens.
 */
export const heroSize = (): "w1280" | "original" => (window.innerWidth * (window.devicePixelRatio || 1) > 1920 ? "original" : "w1280");

export function genresOf(t: Title): string[] {
  return (t.genres ?? "").split(",").filter(Boolean);
}
