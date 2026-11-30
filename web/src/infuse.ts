import { iosApp } from "./device";
import { titlePath } from "./paths";

/**
 * « Ouvrir dans Infuse » (iPhone, iPad) : la référence du home cinéma Apple lit le fichier d'origine (Dolby Vision,
 * TrueHD, DTS-HD MA, Atmos), sans conversion par le serveur. Infuse reçoit l'adresse du flux avec un jeton de lecture
 * (il ne joint pas le cookie de session) et la position de reprise ; à la fin, il rappelle Kinoria (x-success) avec la
 * position atteinte, enregistrée par la fiche (voir infuseReturn). API : support.firecore.com, « API for Third Party
 * Apps ».
 */

/** iPhone, iPad (iPadOS se présente comme un Mac tactile) ou application Kinoria iOS. */
export const appleMobile =
  iosApp || /iPhone|iPad|iPod/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1);

export async function openInInfuse(o: { id: number; episode?: number; source?: number; start: number; name: string }) {
  const path = o.episode ? `/api/titles/${o.id}/episodes/${o.episode}/stream` : `/api/titles/${o.id}/stream`;
  const r = await fetch(`/api/play-token?path=${encodeURIComponent(path)}`);
  if (!r.ok) throw new Error((await r.text()).trim() || "Lecture impossible.");
  const { token } = (await r.json()) as { token: string };
  // Fichier d'origine, meilleure version (4K, Dolby Vision) sauf version choisie sur la fiche.
  const q = ["direct=1", o.source ? `source=${o.source}` : !o.episode ? "best=1" : "", `t=${token}`].filter(Boolean).join("&");
  const url = `${location.origin}${path}?${q}`;
  // Retour : vers l'application Kinoria (schéma kinoria://), sinon vers la fiche dans le navigateur.
  const back = iosApp
    ? `kinoria://infuse?title=${o.id}${o.episode ? `&ep=${o.episode}` : ""}`
    : `${location.origin}${titlePath(o.id)}?infuse=1${o.episode ? `&ep=${o.episode}` : ""}`;
  const params = new URLSearchParams({
    url,
    filename: o.name,
    position: String(Math.max(0, Math.floor(o.start))),
    "x-success": back,
  });
  location.href = `infuse://x-callback-url/play?${params.toString()}`;
}

/** Retour d'Infuse sur la fiche (?infuse=1&position=…&ep=…) : position atteinte et épisode, sinon null. */
export function infuseReturn(): { position: number; episode?: number } | null {
  const p = new URLSearchParams(location.search);
  if (p.get("infuse") !== "1") return null;
  const position = Number(p.get("position"));
  if (!isFinite(position) || position < 0) return null;
  const ep = Number(p.get("ep"));
  return { position, episode: ep > 0 ? ep : undefined };
}
