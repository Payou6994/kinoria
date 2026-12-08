export const titlePath = (id: number) => `/titre/${id}`;
/** Page of a movie saga. */
export const sagaPath = (id: number) => `/saga/${id}`;
export const personPath = (name: string) => `/personne?nom=${encodeURIComponent(name)}`;
export const playPath = (id: number, episode?: number, source?: number) =>
  (episode ? `/lecture/${id}/episode/${episode}` : `/lecture/${id}`) + (source ? `?source=${source}` : "");
/** Playback address with a forced start position (t=0: start over from the beginning). */
export const startAt = (path: string, t: number) => `${path}${path.includes("?") ? "&" : "?"}t=${Math.floor(t)}`;
/** "Favourites" zapping list of live TV (otherwise: category name). */
export const FAVORITES = "★";
/** "All channels" list, the one the Live page opens on. */
export const ALL_CHANNELS = "*";
/** Channels page, opened on a category, as a channel grid or as the programme guide. */
export const livePagePath = (cat?: string, guide = false) => {
  const q = new URLSearchParams();
  if (cat) q.set("cat", cat);
  if (guide) q.set("vue", "guide");
  const s = q.toString();
  return s ? `/direct?${s}` : "/direct";
};
/** Player for a channel, with its zapping list (category name, or FAVORITES). */
/**
 * replay: start (Unix seconds) of a programme replayed from the channel's archive (ticket #228); from: the moment to
 * play it from (a channel resumed on another device, ticket #231).
 */
export const livePath = (id: number, list: string, replay?: number, from?: number) =>
  `/direct/${id}?liste=${encodeURIComponent(list)}${replay ? `&revoir=${replay}` : ""}${replay && from ? `&depuis=${from}` : ""}`;
