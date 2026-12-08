import { useEffect, useMemo, useState } from "react";
import { LoadError } from "./EmptyState";
import { api, img, type Episode, type Progress, type Title } from "../api";
import { Icon } from "../icons";
import { playPath } from "../paths";
import { watched } from "../progress";
import { navigate } from "../router";
import { locale, t } from "../i18n";

/** Loads the episodes of a series (cached by the server); retry loads them again after a failure. */
export function useEpisodes(id: number, enabled: boolean): [Episode[] | null | "error", () => void] {
  const [eps, setEps] = useState<Episode[] | null | "error">(null);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!enabled) return;
    const ac = new AbortController();
    setEps(null);
    api
      .episodes(id, ac.signal)
      .then((r) => setEps(r.episodes))
      .catch(() => !ac.signal.aborted && setEps("error"));
    return () => ac.abort();
  }, [id, enabled, attempt]);
  return [eps, () => setAttempt((n) => n + 1)];
}

const minutes = (s?: number) => (s ? t("{n} min", { n: Math.max(1, Math.round(s / 60)) }) : "");

/** Muted line under an episode's title (mockup « Épisodes »): duration, time left or air date. */
function episodeFacts(e: Episode, seen: number): string {
  const parts = [minutes(e.duration)];
  if (seen > 0 && seen < 1 && e.duration) parts.push(t("reste {n} min", { n: Math.max(1, Math.round((e.duration * (1 - seen)) / 60)) }));
  else if (e.airDate) {
    const d = new Date(e.airDate);
    const opts: Intl.DateTimeFormatOptions = { day: "numeric", month: "long", year: "numeric" }; // i18n-ignore: date format options
    if (!Number.isNaN(d.getTime())) parts.push(t("Diffusé le {date}", { date: d.toLocaleDateString(locale(), opts) }));
  }
  return parts.filter(Boolean).join(" · ");
}

/** Seasons (tabs) and episode list; a click starts playback. */
export function Episodes({
  title,
  episodes,
  progress = [],
  onWatched,
  source,
  onRetry,
}: {
  title: Title;
  episodes: Episode[] | null | "error";
  progress?: Progress[];
  /** Version of the series chosen on the details page (otherwise the device's default version). */
  source?: number;
  onWatched?: (on: boolean, part: { episode?: number; season?: number }) => void;
  /** Loads the episodes again after a failure (« Réessayer »). */
  onRetry?: () => void;
}) {
  const seasons = useMemo(
    () => (Array.isArray(episodes) ? [...new Set(episodes.map((e) => e.season))].sort((a, b) => a - b) : []),
    [episodes],
  );
  const [season, setSeason] = useState<number>();
  const current = season ?? seasons[0];

  if (episodes === "error")
    return (
      <section className="episodes">
        <LoadError kicker={t("Épisodes")} error={new Error(t("Impossible de charger les épisodes pour le moment."))} onRetry={() => onRetry?.()} />
      </section>
    );
  if (!episodes) return <p className="episodes-note muted">{t("Chargement des épisodes…")}</p>;
  if (!episodes.length) return <p className="episodes-note muted">{t("Aucun épisode disponible pour cette série.")}</p>;

  const list = episodes.filter((e) => e.season === current);
  const done = (e: Episode) => !!progress.find((p) => p.episode === String(e.id))?.finished;
  const seasonSeen = list.length > 0 && list.every(done);
  return (
    <section className="episodes" data-nav-row>
      <div className="episodes-head">
        <h2>{t("Épisodes")}</h2>
        {seasons.length > 1 && (
          <div className="season-tabs" role="tablist" aria-label={t("Saisons")}>
            {seasons.map((s) => (
              <button
                key={s}
                role="tab"
                aria-selected={s === current}
                className={`season-tab${s === current ? " active" : ""}`}
                onClick={() => setSeason(s)}
                data-nav-item
              >
                {s === 0 ? t("Bonus") : t("Saison {n}", { n: s })}
              </button>
            ))}
          </div>
        )}
        {onWatched && (
          <button
            className="episodes-season-mark"
            onClick={() => onWatched(!seasonSeen, { season: current })}
            title={seasonSeen ? t("Marquer la saison comme pas vue") : t("Marquer la saison comme vue")}
            data-nav-item
          >
            <Icon name={seasonSeen ? "check" : "eye"} size={18} />
            {seasonSeen ? t("Saison vue") : t("Marquer la saison comme vue")}
          </button>
        )}
      </div>
      <ol className="episode-list">
        {list.map((e) => {
          const seen = watched(progress.find((p) => p.episode === String(e.id)));
          return (
            <li key={e.id} className={done(e) ? "seen" : undefined}>
              <button className="episode" onClick={() => navigate(playPath(title.id, e.id, source))} data-nav-item>
                <span className="episode-num">{e.number}</span>
                <span className="episode-thumb">
                  {e.image || title.backdrop ? (
                    <img src={img(e.image || title.backdrop, "w300")} alt="" loading="lazy" onError={(ev) => (ev.currentTarget.style.visibility = "hidden")} />
                  ) : null}
                  <span className="episode-play">
                    <Icon name="play" size={22} />
                  </span>
                  {seen > 0 && (
                    <span className="progress-bar episode-bar">
                      <span style={{ width: `${seen * 100}%` }} />
                    </span>
                  )}
                </span>
                <span className="episode-text">
                  <span className="episode-title">{e.name || t("Épisode {n}", { n: e.number })}</span>
                  {episodeFacts(e, seen) && <span className="episode-facts muted">{episodeFacts(e, seen)}</span>}
                  {e.plot && <span className="episode-plot muted">{e.plot}</span>}
                </span>
              </button>
              {onWatched && (
                <button
                  data-nav-item
                  className={`episode-mark${done(e) ? " on" : ""}`}
                  onClick={() => onWatched(!done(e), { episode: e.id })}
                  aria-pressed={done(e)}
                  aria-label={done(e) ? t("Marquer comme pas vu : épisode {n}", { n: e.number }) : t("Marquer comme vu : épisode {n}", { n: e.number })}
                  title={done(e) ? t("Vu · marquer comme pas vu") : t("Marquer comme vu")}
                >
                  <Icon name="eye" size={16} />
                </button>
              )}
            </li>
          );
        })}
      </ol>
    </section>
  );
}
