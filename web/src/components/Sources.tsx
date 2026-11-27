import { useEffect, useState } from "react";
import { api, type Source } from "../api";
import { nativePlayer } from "../device";

/** Charge les versions d'un film (qualités), mises en cache par le serveur. */
export function useSources(id: number, enabled: boolean): Source[] | null {
  const [sources, setSources] = useState<Source[] | null>(null);
  useEffect(() => {
    if (!enabled) return;
    const ac = new AbortController();
    setSources(null);
    api
      // Lecteur natif (Kinoria TV) : la TV lit la 4K et le Dolby Vision, la meilleure version est proposée d'abord.
      .sources(id, !!nativePlayer(), ac.signal)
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
    <div className="source-picker" role="radiogroup" aria-label="Version">
      <span className="muted">Version :</span>
      {sources.map((s) => (
        <button
          key={s.id}
          role="radio"
          aria-checked={s.id === value}
          className={`season-tab${s.id === value ? " active" : ""}`}
          onClick={() => onChange(s.id)}
          title={s.category ? `Catégorie du fournisseur : ${s.category}` : undefined}
          data-nav-item
        >
          {s.label}
        </button>
      ))}
    </div>
  );
}
