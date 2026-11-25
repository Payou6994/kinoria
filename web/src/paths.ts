export const titlePath = (id: number) => `/titre/${id}`;
export const personPath = (name: string) => `/personne?nom=${encodeURIComponent(name)}`;
export const playPath = (id: number, episode?: number, source?: number) =>
  (episode ? `/lecture/${id}/episode/${episode}` : `/lecture/${id}`) + (source ? `?source=${source}` : "");
