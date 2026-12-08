import { useEffect, useMemo, useState } from "react";
import { LoadError } from "./EmptyState";
import { api, type Channel, type ChannelGroup, type Programme, type Slot } from "../api";
import { useChannelFavorites } from "../favorites";
import { Icon } from "../icons";
import { ALL_CHANNELS, FAVORITES, livePagePath, livePath } from "../paths";
import { useProfile } from "../profile";
import { navigate, useLocation } from "../router";
import { LiveGuide } from "./LiveGuide";
import { locale, t } from "../i18n";

// Live TV: a row of categories (Favourites, then the provider's) and the grid of the chosen channels.
// Choosing a channel starts it (LivePlayer); zapping then stays in the same category. Favourites are added during
// playback (OK, then "Add to favourites").

/** Displayed name of a category: without the provider's country prefix if it is common to all ("FR | "). */
function shortName(name: string, prefix: string) {
  return prefix && name.startsWith(prefix) ? name.slice(prefix.length).trim() || name : name;
}

/**
 * Prefix common to all categories, cut after its last separator ("ⓘTV ║ ", "FR | "): never removes
 * part of a word ("ⓘTV ║ FRANCE FHD" and "ⓘTV ║ FRANCE 4K" have "ⓘTV ║ " in common, not "FRANCE").
 */
/** All channels, in the provider's numbering order (channels without a number at the end). */
export function allChannels(groups: ChannelGroup[]): Channel[] {
  const n = (c: Channel) => c.num || Number.MAX_SAFE_INTEGER;
  return groups.flatMap((g) => g.channels).sort((a, b) => n(a) - n(b));
}

export function commonPrefix(groups: ChannelGroup[]) {
  if (groups.length < 2) return "";
  let p = groups[0].name;
  for (const g of groups) {
    while (p && !g.name.startsWith(p)) p = p.slice(0, -1);
  }
  let cut = -1;
  for (const m of p.matchAll(/[║|│┃:»]|\s-\s/g)) cut = (m.index ?? 0) + m[0].length;
  return cut > 0 ? p.slice(0, cut) : "";
}

// Time formatter, rebuilt when the interface language changes.
let hm: { loc: string; f: Intl.DateTimeFormat } | undefined;
function hourFormat() {
  const loc = locale();
  if (hm?.loc !== loc) hm = { loc, f: new Intl.DateTimeFormat(loc, { hour: "2-digit", minute: "2-digit" }) };
  return hm.f;
}
/** Time of a programme (Unix seconds or ISO date). */
export const clock = (t: number | string) => hourFormat().format(typeof t === "number" ? t * 1000 : new Date(t));

/** Elapsed fraction of a programme, between 0 and 1. */
export function elapsed(start: number, stop: number, now = Date.now() / 1000) {
  return stop > start ? Math.min(1, Math.max(0, (now - start) / (stop - start))) : 0;
}

/** Programme currently on a channel: title and progress bar (nothing without a guide). */
function NowOn({ now }: { now?: Slot }) {
  if (!now) return null;
  return (
    <span className="channel-now" title={`${clock(now.start)} – ${clock(now.stop)} · ${now.title}`}>
      <span className="channel-now-title">{now.title}</span>
      <span className="channel-now-bar">
        <span style={{ width: `${Math.round(elapsed(now.start, now.stop) * 100)}%` }} />
      </span>
    </span>
  );
}

export function ChannelLogo({ channel }: { channel: Channel }) {
  const [failed, setFailed] = useState(false);
  if (channel.logo && !failed) {
    return <img className="channel-logo" src={`/api/live/${channel.id}/logo`} alt="" loading="lazy" onError={() => setFailed(true)} />;
  }
  // No logo: channel initials.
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

function ChannelTile({ channel, favorite, onPlay }: { channel: Channel; favorite: boolean; onPlay: () => void }) {
  const label = favorite ? t("Regarder {name} (favorite)", { name: channel.name }) : t("Regarder {name}", { name: channel.name });
  return (
    <button className={`channel${favorite ? " favorite" : ""}`} data-nav-item onClick={onPlay} aria-label={label} title={label}>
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
      <NowOn now={channel.now} />
    </button>
  );
}

export function LivePage() {
  const [groups, setGroups] = useState<ChannelGroup[] | null>(null);
  const [error, setError] = useState<unknown>();
  const [attempt, setAttempt] = useState(0); // « Réessayer » after a failed load
  const favorites = useChannelFavorites();
  // Chosen category and view, kept in the address: they are restored when coming back from the player.
  const { params } = useLocation();
  const current = params.get("cat") ?? undefined;
  const guide = params.get("vue") === "guide";
  const setCurrent = (cat: string, asGuide = guide) => navigate(livePagePath(cat, asGuide), { replace: true, keepScroll: true });
  const profile = useProfile();
  // A channel this profile stopped on another device: resumed from the archive where it was left (ticket #231).
  const [resume, setResume] = useState<{ channel: Channel; at: number; programme: Programme } | null>(null);
  useEffect(() => {
    if (!profile) return;
    const ac = new AbortController();
    api
      .liveResume(profile.id, ac.signal)
      .then(setResume)
      .catch(() => {});
    return () => ac.abort();
  }, [profile]);

  useEffect(() => {
    const ac = new AbortController();
    const load = () =>
      api
        .live(ac.signal)
        .then((r) => {
          setGroups(r.categories);
          setError(undefined);
        })
        .catch((e) => !ac.signal.aborted && setError(e ?? new Error()));
    void load();
    // The guide moves on: "now" is re-read every two minutes.
    const t = window.setInterval(() => void load(), 120_000);
    return () => {
      window.clearInterval(t);
      ac.abort();
    };
  }, [attempt]);

  const byId = useMemo(() => {
    const m = new Map<number, Channel>();
    for (const g of groups ?? []) for (const c of g.channels) m.set(c.id, c);
    return m;
  }, [groups]);
  const favChannels = favorites.ids.map((id) => byId.get(id)).filter((c): c is Channel => !!c);
  const prefix = useMemo(() => commonPrefix(groups ?? []), [groups]);

  if (error !== undefined && !groups)
    return (
      <section className="pad">
        <LoadError kicker={t("TV en direct")} error={error} onRetry={() => setAttempt((n) => n + 1)} />
      </section>
    );
  if (!groups) return <section className="page" />;
  if (groups.length === 0) {
    return (
      <section className="page">
        <h1 className="page-title">{t("En direct")}</h1>
        <p className="muted">{t("Aucune chaîne : le compte ne propose pas la TV en direct, ou toutes ses catégories sont exclues dans l'administration.")}</p>
      </section>
    );
  }

  // Displayed category: the chosen one, otherwise favourites if any, otherwise the first.
  // Displayed list: all channels by default; favourites and categories act as filters.
  const selected = current ?? ALL_CHANNELS;
  const shown =
    selected === ALL_CHANNELS
      ? allChannels(groups)
      : selected === FAVORITES
        ? favChannels
        : (groups.find((g) => g.name === selected)?.channels ?? []);

  // replay: start of a past programme to replay from the channel's archive (guide, ticket #228).
  const play = (id: number, replay?: number) => {
    setCurrent(selected); // when coming back from the player, the same category (and the same view) stays displayed
    navigate(livePath(id, selected, replay));
  };

  return (
    <section className="page live-page">
      <div className="live-head" data-nav-row>
        <h1 className="page-title">{t("En direct")}</h1>
        <div className="live-views" role="tablist" aria-label={t("Affichage")}>
          <button className={`live-cat${guide ? "" : " active"}`} data-nav-item role="tab" aria-selected={!guide} onClick={() => setCurrent(selected, false)}>
            {t("Chaînes")}
          </button>
          <button className={`live-cat${guide ? " active" : ""}`} data-nav-item role="tab" aria-selected={guide} onClick={() => setCurrent(selected, true)}>
            {t("Guide des programmes")}
          </button>
        </div>
      </div>
      {resume && (
        <div className="live-resume" data-nav-row>
          <span className="live-resume-logo">
            <ChannelLogo channel={resume.channel} />
          </span>
          <span className="live-resume-text">
            <b>{t("Reprendre {name}", { name: resume.channel.name })}</b>
            <small className="muted">
              {t("« {title} », là où vous l'aviez laissée ({time})", { title: resume.programme.title, time: clock(resume.at) })}
            </small>
          </span>
          <button
            className="btn btn-play"
            data-nav-item
            onClick={() => navigate(livePath(resume.channel.id, selected, Date.parse(resume.programme.start) / 1000, resume.at))}
          >
            {t("Reprendre")}
          </button>
        </div>
      )}
      <div className="live-cats" data-nav-row role="tablist" aria-label={t("Catégories de chaînes")}>
        <button
          className={`live-cat${selected === ALL_CHANNELS ? " active" : ""}`}
          data-nav-item
          role="tab"
          aria-selected={selected === ALL_CHANNELS}
          onClick={() => setCurrent(ALL_CHANNELS)}
        >
          {t("Toutes")} <span className="live-cat-count">{byId.size}</span>
        </button>
        <button
          className={`live-cat${selected === FAVORITES ? " active" : ""}`}
          data-nav-item
          role="tab"
          aria-selected={selected === FAVORITES}
          onClick={() => setCurrent(FAVORITES)}
        >
          <Icon name="star" size={14} /> {t("Favoris")}{favChannels.length ? ` (${favChannels.length})` : ""}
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
      {guide ? (
        <LiveGuide list={selected} pid={profile?.id ?? 0} onPlay={play} />
      ) : shown.length === 0 ? (
        <p className="muted">{t("Aucune chaîne favorite : pendant la lecture d'une chaîne, appuyez sur OK puis « Ajouter aux favoris ».")}</p>
      ) : (
        <div className="channel-grid" data-nav-row data-nav-grid role="tabpanel">
          {shown.map((c) => (
            <ChannelTile
              key={c.id}
              channel={c}
              favorite={favorites.has(c.id)}
              onPlay={() => play(c.id)}
            />
          ))}
        </div>
      )}
    </section>
  );
}
