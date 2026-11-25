export const titlePath = (id: number) => `/titre/${id}`;
export const personPath = (name: string) => `/personne?nom=${encodeURIComponent(name)}`;
export const playPath = (id: number, episode?: number, source?: number) =>
  (episode ? `/lecture/${id}/episode/${episode}` : `/lecture/${id}`) + (source ? `?source=${source}` : "");
/** Adresse de lecture avec une position de départ imposée (t=0 : recommencer du début). */
export const startAt = (path: string, t: number) => `${path}${path.includes("?") ? "&" : "?"}t=${Math.floor(t)}`;
