/** Pistes audio et sous-titres annoncées par le serveur (lues par ffmpeg au démarrage d'une conversion). */
export interface Track {
  kind: "audio" | "subtitle";
  index: number;
  lang?: string;
  codec?: string;
  channels?: string;
  title?: string;
  default?: boolean;
  forced?: boolean;
}

// Codes ISO 639-2 (dans les fichiers) vers ISO 639-1 (pour Intl.DisplayNames).
const iso2: Record<string, string> = {
  fre: "fr", fra: "fr", eng: "en", ger: "de", deu: "de", spa: "es", ita: "it", por: "pt", dut: "nl", nld: "nl",
  jpn: "ja", kor: "ko", chi: "zh", zho: "zh", rus: "ru", ara: "ar", tur: "tr", pol: "pl", swe: "sv", dan: "da",
  nor: "no", fin: "fi", gre: "el", ell: "el", heb: "he", hin: "hi", tha: "th", vie: "vi", ukr: "uk", ces: "cs",
  cze: "cs", hun: "hu", ron: "ro", rum: "ro",
};

let names: Intl.DisplayNames | undefined;
try {
  names = new Intl.DisplayNames(["fr"], { type: "language" });
} catch {
  names = undefined;
}

export function languageName(code?: string): string {
  if (!code) return "Langue inconnue";
  const c = iso2[code] ?? code;
  const n = names?.of(c);
  return n && n !== c ? n.charAt(0).toUpperCase() + n.slice(1) : code.toUpperCase();
}

const codecs: Record<string, string> = { ac3: "Dolby Digital", eac3: "Dolby Digital+", truehd: "TrueHD", dts: "DTS", aac: "AAC", mp3: "MP3", opus: "Opus", flac: "FLAC" };

function channels(c?: string) {
  if (!c) return "";
  if (c.startsWith("5.1")) return "5.1";
  if (c.startsWith("7.1")) return "7.1";
  if (c === "stereo") return "stéréo";
  if (c === "mono") return "mono";
  return c;
}

/** « Français · VFF · Dolby Digital 5.1 » */
export function trackLabel(t: Track): string {
  const tech = [t.codec ? (codecs[t.codec] ?? t.codec.toUpperCase()) : "", channels(t.channels)].filter(Boolean).join(" ");
  return [languageName(t.lang), t.title, tech].filter(Boolean).join(" · ");
}

const PREF = "bingarr.audioLang";

export function preferredAudioLang(): string | undefined {
  try {
    return localStorage.getItem(PREF) ?? undefined;
  } catch {
    return undefined;
  }
}

export function setPreferredAudioLang(lang?: string) {
  try {
    if (lang) localStorage.setItem(PREF, lang);
  } catch {
    /* stockage indisponible : la préférence n'est simplement pas retenue */
  }
}

/** Index de la piste audio à prendre d'office : celle de la langue préférée, sinon la première (0). */
export function pickAudio(tracks: Track[]): number {
  const pref = preferredAudioLang();
  const audio = tracks.filter((t) => t.kind === "audio");
  const same = (a?: string, b?: string) => !!a && !!b && (iso2[a] ?? a) === (iso2[b] ?? b);
  return audio.find((t) => same(t.lang, pref))?.index ?? 0;
}
