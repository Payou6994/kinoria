import { useEffect, useState } from "react";
import { api, type Source } from "../api";
import { nativePlayer } from "../device";
import { capsParam, hevcParam } from "../hevc";
import { locale, t } from "../i18n";

/** Charge les versions d'un film (qualités), mises en cache par le serveur. */
export function useSources(id: number, enabled: boolean): Source[] | null {
  const [sources, setSources] = useState<Source[] | null>(null);
  useEffect(() => {
    if (!enabled) return;
    const ac = new AbortController();
    setSources(null);
    api
      // Lecteur natif (TV, iOS) : il lit tout, la version la plus fidèle est proposée d'abord ; un navigateur
      // annonce ce qu'il sait lire.
      .sources(id, nativePlayer() ? "best=1" : [capsParam(), hevcParam()].filter(Boolean).join("&"), ac.signal)
      .then((r) => setSources(r.sources))
      .catch(() => !ac.signal.aborted && setSources([]));
    return () => ac.abort();
  }, [id, enabled]);
  return sources;
}

/** Choix de la version quand le film existe en plusieurs qualités. */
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
        </button>
      ))}
    </div>
  );
}

/** Détail d'une version au survol : son, débit et catégorie du fournisseur. */
function sourceDetail(s: Source): string | undefined {
  const parts = [
    s.audio ? t("Son : {audio}", { audio: s.audio }) : "",
    s.bitrate ? t("Débit : {rate} Mb/s", { rate: (s.bitrate / 1000).toLocaleString(locale(), { minimumFractionDigits: 1, maximumFractionDigits: 1 }) }) : "",
    s.category ? t("Catégorie du fournisseur : {category}", { category: s.category }) : "",
  ].filter(Boolean);
  return parts.length ? parts.join("\n") : undefined;
}
