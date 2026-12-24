import type { Episode, Title } from "../api";
import { t } from "../i18n";
import type { Track } from "../tracks";

// Player helpers taken out of Player.tsx.

/** What /api/play/{id} returns. */
export interface PlayInfo {
  mode: "direct" | "remux" | "transcode";
  container: string;
  duration: number;
  title: Title;
  episode?: Episode;
  next?: Episode | null;
  tracks?: Track[];
  resolution?: string;
  hdr?: string;
  /** HDR the GPU failed to convert during a previous conversion: washed-out colours. */
  tonemapOff?: boolean;
  /** Frame rate from the technical details (0: unknown), for the native players' display rate matching. */
  frameRate?: number;
  /** Opening credits of the episode's file, in seconds, when known (« Passer le générique »). */
  intro?: { start: number; end: number };
  /** Start of the end credits, in seconds, when known (next episode card). */
  credits?: number;
}

export const fmt = (s: number) => {
  if (!isFinite(s) || s < 0) s = 0;
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = Math.floor(s % 60);
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${String(sec).padStart(2, "0")}` : `${m}:${String(sec).padStart(2, "0")}`;
};

/** Explains a playback error: briefly requests the stream again to read the server's message. */
export async function explain(url: string, mediaError: MediaError | null): Promise<string> {
  const ac = new AbortController();
  try {
    const r = await fetch(url, { signal: ac.signal, headers: { Range: "bytes=0-0" } });
    if (!r.ok) return (await r.text()).trim() || t("Erreur du serveur (HTTP {status}).", { status: r.status });
  } catch {
    return t("Le serveur ne répond pas.");
  } finally {
    ac.abort();
  }
  if (mediaError?.code === MediaError.MEDIA_ERR_SRC_NOT_SUPPORTED || mediaError?.code === MediaError.MEDIA_ERR_DECODE) {
    return t("Ce navigateur ne sait pas lire la vidéo de ce fichier (souvent du HEVC/H.265). Essayez Safari, Edge ou Chrome sous Windows.");
  }
  return t("La lecture s'est interrompue.");
}

/**
 * How the browser gets the version played, in words: a short text for the top bar and its full explanation.
 * soundOut is what became of the sound: "copy", "surround", "aac51" or "aac".
 */
export function formatInfo(info: PlayInfo, soundOut: string): { title: string; text: string } {
  const remux = info.mode === "remux";
  const title = info.mode === "transcode"
    ? info.tonemapOff
      ? t("Image réencodée en H.264 par le GPU du serveur, mais le HDR n'a pas pu être converti : couleurs délavées. Une version H.264 ou un appareil qui lit le HEVC donnera une image juste.")
      : t("Image réencodée en H.264 par le GPU du serveur (ce navigateur ne lit pas le HEVC), HDR converti en SDR")
    : remux
      ? soundOut === "copy"
        ? t("Image et son d'origine recopiés sans perte ; seul le conteneur change (segments HLS)")
        : soundOut === "surround"
          ? t("Image d'origine recopiée sans perte ; son multicanal converti en Dolby Digital Plus 5.1")
          : soundOut === "aac51"
            ? t("Image d'origine recopiée sans perte ; son multicanal converti en AAC 5.1 et le fichier remis au format MP4")
            : t("Image d'origine recopiée sans perte ; seul le son est converti (stéréo AAC) et le fichier remis au format MP4")
      : t("Fichier lu tel quel par le navigateur");
  const text = info.mode === "transcode"
    ? info.tonemapOff
      ? t("transcodage · HDR non converti")
      : t("transcodage")
    : remux
      ? soundOut === "copy"
        ? t("vidéo et son d'origine")
        : soundOut === "surround" || soundOut === "aac51"
          ? t("vidéo d'origine · son 5.1 converti")
          : t("vidéo d'origine · son converti")
      : t("lecture directe");
  return { title, text };
}
