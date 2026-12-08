import { Fragment, useEffect, useState } from "react";
import { api, episodeCode, genresOf, heroSize, HttpError, img, type Collection, type Title } from "../api";
import { nativeBest, tvTrailer } from "../device";
import { Icon } from "../icons";
import { useMyList } from "../mylist";
import { personPath, playPath, sagaPath, startAt } from "../paths";
import { useProfile } from "../profile";
import { resumeAt, seriesTarget, useProgress, watched } from "../progress";
import { reloadWatched, useWatched } from "../watched";
import { navigate } from "../router";
import { EmptyState, LoadError } from "./EmptyState";
import { Episodes, useEpisodes } from "./Episodes";
import { TitleArt, useHeroTrailer } from "./Hero";
import { SourcePicker, useSources } from "./Sources";
import { Row } from "./Row";
import { Card } from "./Card";
import { AudioBadge, hdrClass, Projection, TechBadges, TechButton, useTech } from "./TechInfo";
import { nativePlayer } from "../device";
import { capsParam, hevcParam } from "../hevc";
import { formatRating, t } from "../i18n";


function People({ label, names }: { label: string; names?: string[] }) {
  if (!names?.length) return null;
  return (
    <p className="title-people">
      <span className="muted">{t("{label} :", { label })} </span>
      {names.map((n, i) => (
        <Fragment key={n}>
          {i > 0 && ", "}
          <a href={personPath(n)} onClick={(e) => (e.preventDefault(), navigate(personPath(n)))}>
            {n}
          </a>
        </Fragment>
      ))}
    </p>
  );
}

export function TitlePage({ id }: { id: number }) {
  const [title, setTitle] = useState<Title | null>(null);
  const [similar, setSimilar] = useState<Title[]>([]);
  const [error, setError] = useState<unknown>();
  const [attempt, setAttempt] = useState(0); // « Réessayer » after a failed load

  useEffect(() => {
    const ac = new AbortController();
    setTitle(null);
    setSimilar([]);
    setError(undefined);
    api
      .title(id, ac.signal)
      .then((t) => {
        setTitle(t);
        document.title = `${t.name} – Kinoria`;
      })
      .catch((e) => !ac.signal.aborted && setError(e ?? new Error()));
    api.similar(id, ac.signal).then(setSimilar).catch(() => {});
    return () => {
      ac.abort();
      document.title = "Kinoria";
    };
  }, [id, attempt]);

  // Missing title (404): the « Introuvable » state; anything else (network, server) is not « no longer available ».
  if (error !== undefined && !(error instanceof HttpError && error.status === 404))
    return (
      <div className="pad">
        <LoadError kicker={t("Fiche")} error={error} onRetry={() => setAttempt((n) => n + 1)} back={{ label: t("Retour à l'accueil"), onClick: () => navigate("/") }} />
      </div>
    );
  if (error !== undefined)
    return (
      <div className="pad">
        <EmptyState
          kicker={t("Introuvable")}
          title={t("Ce titre n'est plus disponible")}
          text={t("Le fournisseur l'a retiré du catalogue, ou votre compte n'y a pas accès.")}
          actions={[{ label: t("Retour à l'accueil"), onClick: () => navigate("/"), primary: true }]}
        />
      </div>
    );
  if (!title) return <div className="hero hero-skeleton" />;
  return <TitleView title={title} similar={similar} />;
}

function TitleView({ title, similar }: { title: Title; similar: Title[] }) {
  const list = useMyList();
  const { ref, trailer, soundButton } = useHeroTrailer(title);
  const genres = genresOf(title);
  const series = title.kind === "series";
  const [episodes, retryEpisodes] = useEpisodes(title.id, series);
  const [progressRows, reloadProgress] = useProgress(title.id);
  const progress = progressRows ?? [];
  const pid = useProfile()?.id ?? 0;
  const seen = useWatched(true).has(title.id);
  // Watched / not watched: the movie, or the whole series (or a season, an episode from the episode list).
  const markWatched = (on: boolean, part: { episode?: number; season?: number } = {}) => {
    if (!pid) return;
    api
      .setWatched(pid, title.id, on, part)
      .then(() => {
        reloadProgress();
        void reloadWatched(pid);
      })
      .catch(() => {});
  };
  // Main button: resumes the movie, or the series at the current episode (otherwise the next, otherwise the first).
  const target = series && Array.isArray(episodes) ? seriesTarget(episodes, progress) : undefined;
  const playEp = target?.episode;
  const row = series ? progress.find((p) => p.episode === String(playEp?.id)) : progress.find((p) => !p.episode);
  const resuming = series ? !!target?.resume : resumeAt(row) > 0; // i18n-ignore: comparison, not text
  const canPlay = !series || !!playEp;
  const left = resuming && row?.duration ? Math.max(1, Math.round((row.duration - row.position) / 60)) : 0;
  const sources = useSources(title.id, true);
  const [sourceId, setSourceId] = useState<number>();
  const [trailerError, setTrailerError] = useState(false);
  const choice = sources && sources.length > 1 ? (sources.find((s) => s.id === sourceId) ?? sources.find((s) => s.default)) : undefined;
  // The device plays a lower version than the best one (listed first): say so, rather than look like a downgrade
  // (ticket #250).
  const lowerChoice =
    !sourceId && choice && sources && sources[0].id !== choice.id
      ? t("Cet appareil ne lit pas la version {best} : {chosen} est choisie.", { best: sources[0].label, chosen: choice.label })
      : "";
  // Info for the chosen version; without a choice, the one the device plays by default.
  const tech = useTech(title.id, !series, sourceId ? `source=${sourceId}` : nativePlayer() ? nativeBest() : [capsParam(), hevcParam()].filter(Boolean).join("&"));

  return (
    <article className="title-page">
      <section className="hero title-hero" ref={ref} data-nav-row>
        <img className="hero-img fade" src={img(title.backdrop || title.poster, heroSize())} alt="" onLoad={(e) => e.currentTarget.classList.add("loaded")} />
        {trailer}
        <div className="hero-vignette" />
        <div className="hero-info">
          <TitleArt title={title} className="hero-title" />
          <p className="title-meta">
            {title.new && <span className="new-badge">{t("Nouveau")}</span>}
            {title.rating ? <span className="score">★ {formatRating(title.rating)}</span> : null}
            {title.year ? <span>{title.year}</span> : null}
            <span className="badge">{series ? t("Série") : t("Film")}</span>
            {choice ? (
              <>
                {choice.resolution && <span className={`badge badge-res${choice.resolution === "4K" ? " uhd" : ""}`}>{choice.resolution}</span>}
                {choice.hdr && <span className={`badge badge-res${hdrClass(choice.hdr)}`}>{choice.hdr}</span>}
                <AudioBadge audio={choice.audio} />
              </>
            ) : (
              <TechBadges tech={tech} />
            )}
          </p>
          {!series && <Projection tech={tech} minutes={title.duration ? Math.round(title.duration / 60) : undefined} />}
          {lowerChoice && <p className="version-note muted">{lowerChoice}</p>}
          <p className="title-synopsis">{title.description || t("Pas de résumé disponible.")}</p>
          {trailerError && <p className="error" role="alert">{t("Aucune application ne sait ouvrir la bande-annonce sur cet appareil (YouTube absent).")}</p>}
          <div className="hero-actions">
            <button
              className="btn btn-play"
              disabled={!canPlay}
              title={playEp ? (resuming ? t("Reprendre : {episode}", { episode: episodeCode(playEp) }) : t("Lecture : {episode}", { episode: episodeCode(playEp) })) : resuming ? t("Reprendre") : t("Lecture")}
              onClick={() => navigate(playPath(title.id, playEp?.id, choice?.id))}
              data-nav-item
            >
              <Icon name="play" size={24} /> {resuming ? t("Reprendre") : t("Lecture")}
              {playEp ? ` ${episodeCode(playEp)}` : ""}
            </button>
            {title.trailer && tvTrailer() && (
              <button
                className="btn btn-more"
                onClick={() => {
                  if (!tvTrailer()?.(title.trailer!)) setTrailerError(true);
                }}
                data-nav-item
              >
                <Icon name="play" size={24} /> {t("Bande-annonce")}
              </button>
            )}
            {resuming && (
              <button
                className="btn btn-more btn-icon"
                title={t("Reprendre du début")}
                aria-label={t("Recommencer")}
                onClick={() => navigate(startAt(playPath(title.id, playEp?.id, choice?.id), 0))}
                data-nav-item
              >
                <Icon name="back10" size={24} />
                <span className="btn-label">{t("Recommencer")}</span>
              </button>
            )}
            <button
              className="btn btn-more btn-icon"
              onClick={() => list.toggle(title.id)}
              title={list.has(title.id) ? t("Retirer de ma liste") : t("Ajouter à ma liste")}
              aria-label={list.has(title.id) ? t("Dans ma liste") : t("Ma liste")}
              data-nav-item
            >
              <Icon name={list.has(title.id) ? "check" : "plus"} size={24} />
              <span className="btn-label">{list.has(title.id) ? t("Dans ma liste") : t("Ma liste")}</span>
            </button>
            <button
              className={`btn btn-more btn-icon${seen ? " is-on" : ""}`}
              onClick={() => markWatched(!seen)}
              disabled={series && !Array.isArray(episodes)}
              title={seen ? t("Marquer comme pas vu") : series ? t("Marquer toute la série comme vue") : t("Marquer comme vu")}
              aria-pressed={seen}
              aria-label={seen ? t("Vu") : t("Marquer comme vu")}
              data-nav-item
            >
              <Icon name={seen ? "check" : "eye"} size={24} />
              <span className="btn-label">{seen ? t("Vu") : t("Marquer comme vu")}</span>
            </button>
            {!series && <TechButton tech={tech} />}
          </div>
          {resuming && row && (
            <div className="title-progress">
              <span className="progress-bar">
                <span style={{ width: `${watched(row) * 100}%` }} />
              </span>
              {left > 0 && <span className="muted">{t("Il reste {n} min", { n: left })}</span>}
            </div>
          )}
          {sources && <SourcePicker sources={sources} value={choice?.id} onChange={setSourceId} />}
          <div className="title-facts">
            <People label={t("Distribution")} names={title.cast?.slice(0, 6)} />
            <People label={series ? t("Création") : t("Réalisation")} names={title.directors} />
            {genres.length > 0 && (
              <p>
                <span className="muted">{t("Genres :")} </span>
                {genres.map((g) => t(g)).join(", ")}
              </p>
            )}
          </div>
        </div>
        <div className="hero-side">{soundButton}</div>
      </section>
      <div className="rows over-hero">
        {series && <Episodes title={title} episodes={episodes} progress={progress} onWatched={markWatched} source={sourceId} onRetry={retryEpisodes} />}
        <SagaRow title={title} />
        {similar.length > 0 && <Row row={{ id: "similar", title: t("Titres similaires"), items: similar }} />}
      </div>
    </article>
  );
}

/** « Toute la saga » (ticket #235): the films of the movie's saga in release order, numbered, this one framed; the
 * row's title opens the saga's page. Nothing for a film outside a saga, or alone in it in the catalogue. */
function SagaRow({ title }: { title: Title }) {
  const [saga, setSaga] = useState<Collection | null>(null);
  useEffect(() => {
    setSaga(null);
    if (!title.collectionId) return;
    const ac = new AbortController();
    api
      .collection(title.collectionId, ac.signal)
      .then(setSaga)
      .catch(() => {});
    return () => ac.abort();
  }, [title.collectionId]);
  if (!saga || saga.titles.length < 2) return null;
  return (
    <Row
      row={{ id: "saga", title: t("Toute la saga · {name}", { name: saga.name }), items: saga.titles }}
      renderItem={(it, i) => <Card title={it} order={i + 1} current={it.id === title.id} />}
      onTitle={() => navigate(sagaPath(saga.id))}
    />
  );
}
