import { useEffect, useRef, useState, type ReactNode } from "react";
import { api, type Tech } from "../api";
import { nativePlayer } from "../device";
import { browserPlaysHEVC } from "../hevc";
import { Icon } from "../icons";
import { audioName, languageName, premiumAudio } from "../tracks";
import { locale, t } from "../i18n";
import { useBackClose } from "../useBackClose";
import { useFocusTrap } from "../useFocusTrap";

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

/** One line per audio track when the info gives them all, otherwise the first one. */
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

/** Main audio of an info sheet: "Dolby TrueHD Atmos 7.1". */
export function techAudio(tech: Tech): string {
  return [audioName(tech.audioCodec, tech.audioProfile), channels(tech.channels)].filter(Boolean).join(" ");
}

/** Loads a movie's technical info; query designates the version (source=…, best=1 or caps=…, see api.tech). */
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

/** Chip colour per format ("Avant-première" style): Dolby Vision purple, HDR yellow, immersive audio cyan. */
export function hdrClass(hdr?: string): string {
  if (!hdr) return "";
  return hdr === "Dolby Vision" ? " q-dv" : " q-hdr";
}

/** Audio badge when it is high-end (Atmos, DTS:X, TrueHD, DTS-HD MA). */
export function AudioBadge({ audio }: { audio?: string }) {
  if (!premiumAudio(audio)) return null;
  return <span className="badge badge-res q-atmos">{audio!.replace(/ (7\.1|5\.1|stéréo|stereo|mono|\d+ canaux|\d+ channels)$/, "")}</span>;
}

/** Short badges: resolution, HDR and high-end audio. */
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

/**
 * Projection strip of the mockup: what makes the version high fidelity, in the words of a projection
 * booth: aspect ratio, video codec and depth, HDR format, audio, runtime.
 */
export function Projection({ tech, minutes }: { tech: Tech | null | "error"; minutes?: number }) {
  if (!tech || tech === "error") return null;
  const parts: ReactNode[] = [];
  if (tech.width && tech.height) {
    parts.push(<b key="ar">{(tech.width / tech.height).toLocaleString(locale(), { minimumFractionDigits: 2, maximumFractionDigits: 2 })}:1</b>);
  }
  const codec = tech.videoCodec ? ({ hevc: "HEVC", h264: "H.264", av1: "AV1", vp9: "VP9" } as Record<string, string>)[tech.videoCodec] ?? tech.videoCodec.toUpperCase() : "";
  if (codec) parts.push(<span key="v">{codec}{tech.hdr ? <> <b>{t("10 bits")}</b></> : null}</span>);
  if (tech.hdr) parts.push(<span key="h"><b>{tech.hdr}</b>{tech.hdr === "Dolby Vision" && tech.dvProfile ? ` P${tech.dvProfile}` : ""}</span>);
  const audio = techAudio(tech);
  if (audio) parts.push(<b key="a">{audio}</b>);
  const min = minutes || (tech.duration ? Math.round(tech.duration / 60) : 0);
  if (min > 0) parts.push(<span key="d">{t("{n} min", { n: min })}</span>);
  if (parts.length < 2) return null;
  return <p className="projection">{parts}</p>;
}

/** Quality chips of a title: its best versions' 4K, Dolby Vision, HDR and immersive audio. */
export function QualityChips({ quality }: { quality?: string[] }) {
  const chips: [string, string, string][] = [
    ["4k", "4K", ""],
    ["dv", "Dolby Vision", " q-dv"],
    ["hdr", "HDR", " q-hdr"],
    ["atmos", "Atmos", " q-atmos"],
  ];
  const shown = chips.filter(([k]) => quality?.includes(k) && !(k === "hdr" && quality.includes("dv")));
  if (shown.length === 0) return null;
  return (
    <p className="quality-chips">
      {shown.map(([k, label, cls]) => (
        <span key={k} className={`badge badge-q${cls}`}>
          {label}
        </span>
      ))}
    </p>
  );
}

/** ⋯ button and "Technical information" panel. */
export function TechButton({ tech: state }: { tech: Tech | null | "error" }) {
  const tech = state === "error" ? null : state;
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const outside = (e: MouseEvent) => !ref.current?.contains(e.target as Node) && setOpen(false);
    document.addEventListener("mousedown", outside);
    return () => document.removeEventListener("mousedown", outside);
  }, [open]);
  useBackClose(open, () => setOpen(false));
  const panel = useRef<HTMLDivElement>(null);
  useFocusTrap(panel, open);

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
        [t("Débit mesuré"), tech.measuredBitrate ? t("{rate} Mb/s", { rate: (tech.measuredBitrate / 1000).toLocaleString(locale(), { maximumFractionDigits: 1 }) }) : undefined],
        [t("Durée"), duration(tech.duration)],
        [
          t("Qualité"),
          tech.checked
            ? t("Vérifiée le {date}", { date: new Date(tech.checked * 1000).toLocaleDateString(locale(), { day: "2-digit", month: "2-digit", year: "numeric" }) })
            : t("Non vérifiée"),
        ],
        [t("HDR annoncé"), tech.claimedHdr ? t("{hdr} (absent du fichier)", { hdr: tech.claimedHdr }) : undefined],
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
        <div ref={panel} className="tech-panel" role="dialog" aria-label={t("Informations techniques")}>
          <h3>{t("Informations techniques")}</h3>
          {state === "error" ? (
            <p className="muted">{t("Informations techniques indisponibles pour ce film.")}</p>
          ) : !tech ? (
            <p className="muted" role="status">{t("Chargement…")}</p>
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
