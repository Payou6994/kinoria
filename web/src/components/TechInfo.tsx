import { useEffect, useRef, useState } from "react";
import { api, type Tech } from "../api";
import { nativePlayer } from "../device";
import { browserPlaysHEVC } from "../hevc";
import { Icon } from "../icons";
import { audioName, languageName, premiumAudio } from "../tracks";
import { locale, t } from "../i18n";

const codecNames: Record<string, string> = {
  h264: "H.264 (AVC)",
  hevc: "H.265 (HEVC)",
  av1: "AV1",
  vp9: "VP9",
  mpeg4: "MPEG-4",
  aac: "AAC",
  ac3: "Dolby Digital (AC3)",
  eac3: "Dolby Digital Plus (E-AC3)",
  truehd: "Dolby TrueHD",
  dts: "DTS",
  mp3: "MP3",
  opus: "Opus",
  flac: "FLAC",
};

const codec = (c?: string) => (c ? (codecNames[c] ?? c.toUpperCase()) : undefined);

function channels(n?: number) {
  if (!n) return undefined;
  if (n === 1) return "mono";
  if (n === 2) return t("stéréo");
  if (n === 6) return "5.1";
  if (n === 8) return "7.1";
  return t("{n} canaux", { n });
}

/** Une ligne par piste son quand la fiche les donne toutes, sinon la première. */
function audioRows(tech: Tech): [string, string | undefined][] {
  const tracks = tech.audio ?? [];
  if (tracks.length === 0) return [[t("Audio"), [codec(tech.audioCodec), channels(tech.channels)].filter(Boolean).join(" · ") || undefined]];
  return tracks.map((a, i) => [
    tracks.length > 1 ? t("Audio {n}", { n: i + 1 }) : t("Audio"),
    [a.lang ? languageName(a.lang) : "", a.title ?? "", [audioName(a.codec, a.profile), channels(a.channels)].filter(Boolean).join(" ")]
      .filter(Boolean)
      .join(" · ") || undefined,
  ]);
}

function duration(s?: number) {
  if (!s) return undefined;
  const h = Math.floor(s / 3600);
  const m = Math.round((s % 3600) / 60);
  return h ? t("{h} h {m}", { h, m: String(m).padStart(2, "0") }) : t("{m} min", { m });
}

/** Son principal d'une fiche : « Dolby TrueHD Atmos 7.1 ». */
export function techAudio(tech: Tech): string {
  return [audioName(tech.audioCodec, tech.audioProfile), channels(tech.channels)].filter(Boolean).join(" ");
}

/** Charge la fiche technique d'un film ; query désigne la version (source=…, best=1 ou caps=…, voir api.tech). */
export function useTech(id: number, enabled: boolean, query = ""): Tech | null | "error" {
  const [tech, setTech] = useState<Tech | null | "error">(null);
  useEffect(() => {
    if (!enabled) return;
    const ac = new AbortController();
    setTech(null);
    api
      .tech(id, query, ac.signal)
      .then(setTech)
      .catch(() => !ac.signal.aborted && setTech("error"));
    return () => ac.abort();
  }, [id, enabled, query]);
  return tech;
}

/** Couleur de pastille par format (style « Avant-première ») : Dolby Vision violet, HDR jaune, son immersif cyan. */
export function hdrClass(hdr?: string): string {
  if (!hdr) return "";
  return hdr === "Dolby Vision" ? " q-dv" : " q-hdr";
}

/** Badge du son quand il est haut de gamme (Atmos, DTS:X, TrueHD, DTS-HD MA). */
export function AudioBadge({ audio }: { audio?: string }) {
  if (!premiumAudio(audio)) return null;
  return <span className="badge badge-res q-atmos">{audio!.replace(/ (7\.1|5\.1|stéréo|stereo|mono|\d+ canaux|\d+ channels)$/, "")}</span>;
}

/** Badges courts : définition, HDR et son haut de gamme. */
export function TechBadges({ tech }: { tech: Tech | null | "error" }) {
  if (!tech || tech === "error") return null;
  return (
    <>
      {tech.resolution && <span className={`badge badge-res${tech.resolution === "4K" ? " uhd" : ""}`}>{tech.resolution}</span>}
      {tech.hdr && <span className={`badge badge-res${hdrClass(tech.hdr)}`}>{tech.hdr}</span>}
      <AudioBadge audio={techAudio(tech)} />
    </>
  );
}

/** Bouton ⋯ et panneau « Informations techniques ». */
export function TechButton({ tech: state }: { tech: Tech | null | "error" }) {
  const tech = state === "error" ? null : state;
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const outside = (e: MouseEvent) => !ref.current?.contains(e.target as Node) && setOpen(false);
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("mousedown", outside);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", outside);
      document.removeEventListener("keydown", esc);
    };
  }, [open]);

  const rows: [string, string | undefined][] = tech
    ? [
        [t("Format"), tech.container ? tech.container.toUpperCase() : undefined],
        [
          t("Mode de lecture"),
          nativePlayer()
            ? t("fichier d'origine, lu par l'application")
            : tech.videoCodec === "hevc" && !browserPlaysHEVC()
              ? t("transcodage HEVC → H.264 par le serveur")
              : tech.mode === "direct"
                ? t("directe dans le navigateur")
                : t("vidéo d'origine, son converti par le serveur"),
        ],
        [t("Vidéo"), [codec(tech.videoCodec), tech.width && tech.height ? `${tech.width}×${tech.height}` : undefined, tech.resolution].filter(Boolean).join(" · ") || undefined],
        ["HDR", tech.hdr],
        [t("Images/s"), tech.frameRate],
        ...audioRows(tech),
        [t("Débit"), tech.bitrate ? t("{rate} Mb/s", { rate: (tech.bitrate / 1000).toLocaleString(locale(), { maximumFractionDigits: 1 }) }) : undefined],
        [t("Durée"), duration(tech.duration)],
      ]
    : [];

  return (
    <div className="tech" ref={ref}>
      <button
        className="round big"
        onClick={() => setOpen((o) => !o)}
        aria-expanded={open}
        aria-label={t("Informations techniques")}
        title={t("Informations techniques")}
        data-nav-item
      >
        <Icon name="more" size={22} />
      </button>
      {open && (
        <div className="tech-panel" role="dialog" aria-label={t("Informations techniques")}>
          <h3>{t("Informations techniques")}</h3>
          {state === "error" ? (
            <p className="muted">{t("Informations techniques indisponibles pour ce film.")}</p>
          ) : !tech ? (
            <p className="muted">{t("Chargement…")}</p>
          ) : (
            <dl className="facts">
              {rows
                .filter(([, v]) => v)
                .map(([k, v]) => (
                  <div key={k} className="facts-row">
                    <dt>{k}</dt>
                    <dd>{v}</dd>
                  </div>
                ))}
            </dl>
          )}
          {tech && !tech.videoCodec && <p className="muted small">{t("Le fournisseur ne déclare pas le détail vidéo et audio de ce film.")}</p>}
        </div>
      )}
    </div>
  );
}
