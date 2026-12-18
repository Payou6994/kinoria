import { useEffect, useState } from "react";
import { api, type Source } from "../api";
import { nativeBest, nativePlayer } from "../device";
import { capsParam, hevcParam } from "../hevc";
import { locale, t } from "../i18n";

/** Loads the versions of a movie (qualities), cached by the server. */
export function useSources(id: number, enabled: boolean): Source[] | null {
  const [sources, setSources] = useState<Source[] | null>(null);
  useEffect(() => {
    if (!enabled) return;
    const ac = new AbortController();
    setSources(null);
    api
      // Native player (TV, iOS): it plays everything, the most faithful version is offered first; a browser
      // announces what it can play.
      .sources(id, nativePlayer() ? nativeBest() : [capsParam(), hevcParam()].filter(Boolean).join("&"), ac.signal)
      .then((r) => setSources(r.sources))
      .catch(() => !ac.signal.aborted && setSources([]));
    return () => ac.abort();
  }, [id, enabled]);
  return sources;
}

/** Version choice when the movie exists in several qualities. */
export function SourcePicker({ sources, value, onChange }: { sources: Source[]; value?: number; onChange: (id: number) => void }) {
  if (sources.length < 2) return null;
  return (
    <div className="source-picker" role="radiogroup" aria-label={t("Version")}>
      <span className="muted">{t("Version :")}</span>
      {sources.map((s) => (
        <button
          key={s.id}
          role="radio"
          aria-checked={s.id === value}
          className={`season-tab${s.id === value ? " active" : ""}`}
          onClick={() => onChange(s.id)}
          title={sourceDetail(s)}
          data-nav-item
        >
          {s.label}
          <VersionVerdict s={s} />
        </button>
      ))}
    </div>
  );
}

/** Checked-quality marks of a version: a confirmation, or a muted doubt (never red, the version stays selectable). */
function VersionVerdict({ s }: { s: Source }) {
  const v = s.verdict ?? [];
  const doubts = [v.includes("fake-4k") ? t("4K douteuse") : "", v.includes("low-bitrate") ? t("débit faible") : ""].filter(Boolean);
  if (v.includes("no-hdr")) doubts.push(t("HDR absent"));
  return (
    <>
      {v.includes("4k-ok") && <em className="vf">{t("4K vérifiée")}</em>}
      {v.includes("hdr-ok") && <em className="vf">{t("HDR vérifié")}</em>}
      {doubts.length > 0 && <em className="dbt">{doubts.join(" · ")}</em>}
    </>
  );
}

/** Version details on hover: audio, bitrate and provider category. */
function sourceDetail(s: Source): string | undefined {
  const parts = [
    s.audio ? t("Son : {audio}", { audio: s.audio }) : "",
    s.bitrate ? t("Débit : {rate} Mb/s", { rate: (s.bitrate / 1000).toLocaleString(locale(), { minimumFractionDigits: 1, maximumFractionDigits: 1 }) }) : "",
    s.measuredBitrate ? t("Débit mesuré : {rate} Mb/s", { rate: (s.measuredBitrate / 1000).toLocaleString(locale(), { minimumFractionDigits: 1, maximumFractionDigits: 1 }) }) : "",
    s.category ? t("Catégorie du fournisseur : {category}", { category: s.category }) : "",
  ].filter(Boolean);
  return parts.length ? parts.join("\n") : undefined;
}
