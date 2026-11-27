export const titlePath = (id: number) => `/titre/${id}`;
export const personPath = (name: string) => `/personne?nom=${encodeURIComponent(name)}`;
export const playPath = (id: number, episode?: number, source?: number) =>
  (episode ? `/lecture/${id}/episode/${episode}` : `/lecture/${id}`) + (source ? `?source=${source}` : "");
/** Adresse de lecture avec une position de départ imposée (t=0 : recommencer du début). */
export const startAt = (path: string, t: number) => `${path}${path.includes("?") ? "&" : "?"}t=${Math.floor(t)}`;
/** Liste de zapping « favoris » de la TV en direct (sinon : nom de la catégorie). */
export const FAVORITES = "★";
/** Liste « toutes les chaînes », celle sur laquelle s'ouvre la page En direct. */
export const ALL_CHANNELS = "*";
/** Page des chaînes, ouverte sur une catégorie, en grille de chaînes ou en guide des programmes. */
export const livePagePath = (cat?: string, guide = false) => {
  const q = new URLSearchParams();
  if (cat) q.set("cat", cat);
  if (guide) q.set("vue", "guide");
  const s = q.toString();
  return s ? `/direct?${s}` : "/direct";
};
/** Lecteur d'une chaîne, avec sa liste de zapping (nom de catégorie, ou FAVORITES). */
export const livePath = (id: number, list: string) => `/direct/${id}?liste=${encodeURIComponent(list)}`;
