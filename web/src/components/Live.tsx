import { useEffect, useMemo, useState } from "react";
import { api, type Channel, type ChannelGroup } from "../api";
import { useChannelFavorites } from "../favorites";
import { Icon } from "../icons";

// TV en direct : une rangée de catégories (Favoris, puis celles du fournisseur) et la grille des chaînes choisies.
// Phase 3.1 : liste et favoris ; la lecture arrive à l'étape suivante (3.2).

const FAVORITES = "★";

/** Nom affiché d'une catégorie : sans le préfixe de pays du fournisseur s'il est commun à toutes (« FR | »). */
function shortName(name: string, prefix: string) {
  return prefix && name.startsWith(prefix) ? name.slice(prefix.length).trim() || name : name;
}

function commonPrefix(groups: ChannelGroup[]) {
  if (groups.length < 2) return "";
  const m = /^(\|?\s*[A-Z]{2,4}\s*\|\s*)/.exec(groups[0].name);
  if (!m) return "";
  return groups.every((g) => g.name.startsWith(m[1])) ? m[1] : "";
}

function ChannelLogo({ channel }: { channel: Channel }) {
  const [failed, setFailed] = useState(false);
  if (channel.logo && !failed) {
    return <img className="channel-logo" src={`/api/live/${channel.id}/logo`} alt="" loading="lazy" onError={() => setFailed(true)} />;
  }
  // Pas de logo : initiales de la chaîne.
  const initials = channel.name
    .split(/\s+/)
    .filter((w) => /^[\p{L}\p{N}]/u.test(w) && !/^(HD|FHD|UHD|SD|4K|HEVC|H265)$/i.test(w))
    .slice(0, 3)
    .map((w) => (/^\d+$/.test(w) ? w : w[0]))
    .join("")
    .slice(0, 4)
    .toUpperCase();
  return <span className="channel-initials">{initials || "TV"}</span>;
}

function ChannelTile({ channel, favorite, onToggle }: { channel: Channel; favorite: boolean; onToggle: () => void }) {
  const label = `${channel.name}${favorite ? " (favorite)" : ""} : ${favorite ? "retirer des" : "ajouter aux"} favoris`;
  return (
    <button className={`channel${favorite ? " favorite" : ""}`} data-nav-item onClick={onToggle} aria-pressed={favorite} aria-label={label} title={label}>
      <span className="channel-art">
        <ChannelLogo channel={channel} />
        <span className="channel-star" aria-hidden="true">
          <Icon name="star" size={16} />
        </span>
      </span>
      <span className="channel-name">
        {channel.num ? <span className="channel-num">{channel.num}</span> : null}
        {channel.name}
      </span>
    </button>
  );
}

export function LivePage() {
  const [groups, setGroups] = useState<ChannelGroup[] | null>(null);
  const [error, setError] = useState(false);
  const favorites = useChannelFavorites();
  const [current, setCurrent] = useState<string>();

  useEffect(() => {
    const ac = new AbortController();
    api
      .live(ac.signal)
      .then((r) => setGroups(r.categories))
      .catch(() => !ac.signal.aborted && setError(true));
    return () => ac.abort();
  }, []);

  const byId = useMemo(() => {
    const m = new Map<number, Channel>();
    for (const g of groups ?? []) for (const c of g.channels) m.set(c.id, c);
    return m;
  }, [groups]);
  const favChannels = favorites.ids.map((id) => byId.get(id)).filter((c): c is Channel => !!c);
  const prefix = useMemo(() => commonPrefix(groups ?? []), [groups]);

  if (error) return <section className="page"><p className="muted">Impossible de charger les chaînes.</p></section>;
  if (!groups) return <section className="page" />;
  if (groups.length === 0) {
    return (
      <section className="page">
        <h1 className="page-title">En direct</h1>
        <p className="muted">Aucune chaîne : le compte ne propose pas la TV en direct, ou toutes ses catégories sont exclues dans l'administration.</p>
      </section>
    );
  }

  // Catégorie affichée : celle choisie, sinon les favoris s'il y en a, sinon la première.
  const selected = current ?? (favChannels.length ? FAVORITES : groups[0].name);
  const shown = selected === FAVORITES ? favChannels : (groups.find((g) => g.name === selected)?.channels ?? []);

  return (
    <section className="page live-page">
      <h1 className="page-title">En direct</h1>
      <div className="live-cats" data-nav-row role="tablist" aria-label="Catégories de chaînes">
        <button
          className={`live-cat${selected === FAVORITES ? " active" : ""}`}
          data-nav-item
          role="tab"
          aria-selected={selected === FAVORITES}
          onClick={() => setCurrent(FAVORITES)}
        >
          <Icon name="star" size={14} /> Favoris{favChannels.length ? ` (${favChannels.length})` : ""}
        </button>
        {groups.map((g) => (
          <button
            key={g.name}
            className={`live-cat${selected === g.name ? " active" : ""}`}
            data-nav-item
            role="tab"
            aria-selected={selected === g.name}
            onClick={() => setCurrent(g.name)}
            title={g.name}
          >
            {shortName(g.name, prefix)} <span className="live-cat-count">{g.channels.length}</span>
          </button>
        ))}
      </div>
      {shown.length === 0 ? (
        <p className="muted">Aucune chaîne favorite : choisissez une catégorie et sélectionnez une chaîne pour l'ajouter ici.</p>
      ) : (
        <div className="channel-grid" data-nav-row role="tabpanel">
          {shown.map((c) => (
            <ChannelTile
              key={c.id}
              channel={c}
              favorite={favorites.has(c.id)}
              onToggle={() => {
                setCurrent(selected); // la catégorie affichée ne change pas quand les favoris changent
                favorites.toggle(c.id);
              }}
            />
          ))}
        </div>
      )}
    </section>
  );
}
