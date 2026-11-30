import { Fragment, useEffect, useState } from "react";
import { api, episodeCode, genresOf, heroSize, img, saveProgress, type Title } from "../api";
import { tvTrailer } from "../device";
import { Icon } from "../icons";
import { appleMobile, infuseReturn, openInInfuse } from "../infuse";
import { useMyList } from "../mylist";
import { personPath, playPath, startAt, titlePath } from "../paths";
import { useProfile } from "../profile";
import { resumeAt, seriesTarget, useProgress, watched } from "../progress";
import { reloadWatched, useWatched } from "../watched";
import { navigate } from "../router";
import { Episodes, useEpisodes } from "./Episodes";
import { TitleArt, useHeroTrailer } from "./Hero";
import { SourcePicker, useSources } from "./Sources";
import { Row } from "./Row";
import { TechBadges, TechButton, useTech } from "./TechInfo";


function People({ label, names }: { label: string; names?: string[] }) {
  if (!names?.length) return null;
  return (
    <p className="title-people">
      <span className="muted">{label} : </span>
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
  const [error, setError] = useState(false);

  useEffect(() => {
    const ac = new AbortController();
    setTitle(null);
    setSimilar([]);
    setError(false);
    api
      .title(id, ac.signal)
      .then((t) => {
        setTitle(t);
        document.title = `${t.name} – Kinoria`;
      })
      .catch(() => !ac.signal.aborted && setError(true));
    api.similar(id, ac.signal).then(setSimilar).catch(() => {});
    return () => {
      ac.abort();
      document.title = "Kinoria";
    };
  }, [id]);

  if (error) return <p className="pad muted">Titre introuvable.</p>;
  if (!title) return <div className="hero hero-skeleton" />;
  return <TitleView title={title} similar={similar} />;
}

function TitleView({ title, similar }: { title: Title; similar: Title[] }) {
  const list = useMyList();
  const { ref, trailer, soundButton } = useHeroTrailer(title);
  const genres = genresOf(title);
  const series = title.kind === "series";
  const tech = useTech(title.id, !series);
  const episodes = useEpisodes(title.id, series);
  const [progressRows, reloadProgress] = useProgress(title.id);
  const progress = progressRows ?? [];
  const pid = useProfile()?.id ?? 0;
  const seen = useWatched(true).has(title.id);
  // Vu / pas vu : le film, ou toute la série (ou une saison, un épisode depuis la liste des épisodes).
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
  // Bouton principal : reprise du film, ou de la série à l'épisode en cours (sinon le suivant, sinon le premier).
  const target = series && Array.isArray(episodes) ? seriesTarget(episodes, progress) : undefined;
  const playEp = target?.episode;
  const row = series ? progress.find((p) => p.episode === String(playEp?.id)) : progress.find((p) => !p.episode);
  const resuming = series ? !!target?.resume : resumeAt(row) > 0;
  const canPlay = !series || !!playEp;
  const left = resuming && row?.duration ? Math.max(1, Math.round((row.duration - row.position) / 60)) : 0;
  const sources = useSources(title.id, !series);
  const [sourceId, setSourceId] = useState<number>();
  const [trailerError, setTrailerError] = useState(false);
  const choice = sources && sources.length > 1 ? (sources.find((s) => s.id === sourceId) ?? sources.find((s) => s.default)) : undefined;
  const [infuseError, setInfuseError] = useState<string>();

  // Retour d'Infuse (?infuse=1&position=…) : position atteinte enregistrée, puis adresse de la fiche nettoyée.
  useEffect(() => {
    const ret = infuseReturn();
    if (!ret || !pid) return;
    const key = ret.episode ? String(ret.episode) : undefined;
    const known = progress.find((p) => (p.episode ?? undefined) === key);
    saveProgress(pid, title.id, { episode: ret.episode, position: ret.position, duration: known?.duration || 0 });
    navigate(titlePath(title.id), { replace: true });
    setTimeout(reloadProgress, 500);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- une seule fois, au retour d'Infuse
  }, [pid, title.id]);

  return (
    <article className="title-page">
      <section className="hero title-hero" ref={ref} data-nav-row>
        <img className="hero-img fade" src={img(title.backdrop || title.poster, heroSize())} alt="" onLoad={(e) => e.currentTarget.classList.add("loaded")} />
        {trailer}
        <div className="hero-vignette" />
        <div className="hero-info">
          <TitleArt title={title} className="hero-title" />
          <p className="title-meta">
            {title.new && <span className="new-badge">Nouveau</span>}
            {title.rating ? <span className="score">★ {title.rating.toFixed(1)}</span> : null}
            {title.year ? <span>{title.year}</span> : null}
            <span className="badge">{series ? "Série" : "Film"}</span>
            {choice ? (
              <>
                {choice.resolution && <span className={`badge badge-res${choice.resolution === "4K" ? " uhd" : ""}`}>{choice.resolution}</span>}
                {choice.hdr && <span className="badge badge-res">{choice.hdr}</span>}
              </>
            ) : (
              <TechBadges tech={tech} />
            )}
          </p>
          <p className="title-synopsis">{title.description || "Pas de résumé disponible."}</p>
          {infuseError && <p className="error">{infuseError}</p>}
          {trailerError && <p className="error">Aucune application ne sait ouvrir la bande-annonce sur cet appareil (YouTube absent).</p>}
          <div className="hero-actions">
            <button
              className="btn btn-play"
              disabled={!canPlay}
              title={`${resuming ? "Reprendre" : "Lecture"}${playEp ? ` : ${episodeCode(playEp)}` : ""}`}
              onClick={() => navigate(playPath(title.id, playEp?.id, choice?.id))}
              data-nav-item
            >
              <Icon name="play" size={24} /> {resuming ? "Reprendre" : "Lecture"}
              {playEp ? ` ${episodeCode(playEp)}` : ""}
            </button>
            {appleMobile && canPlay && (
              <button
                className="btn btn-more btn-icon"
                title="Ouvrir dans Infuse : fichier d'origine, Dolby Vision et son sans perte"
                aria-label="Ouvrir dans Infuse"
                onClick={() =>
                  openInInfuse({
                    id: title.id,
                    episode: playEp?.id,
                    source: choice?.id,
                    start: resuming ? resumeAt(row) : 0,
                    name: `${title.name}${playEp ? ` ${episodeCode(playEp)}` : ""}`,
                  }).catch((e) => setInfuseError(e instanceof Error ? e.message : String(e)))
                }
                data-nav-item
              >
                <Icon name="fullscreen" size={24} />
                <span className="btn-label">Infuse</span>
              </button>
            )}
            {title.trailer && tvTrailer() && (
              <button
                className="btn btn-more"
                onClick={() => {
                  if (!tvTrailer()?.(title.trailer!)) setTrailerError(true);
                }}
                data-nav-item
              >
                <Icon name="play" size={24} /> Bande-annonce
              </button>
            )}
            {resuming && (
              <button
                className="btn btn-more btn-icon"
                title="Reprendre du début"
                aria-label="Recommencer"
                onClick={() => navigate(startAt(playPath(title.id, playEp?.id, choice?.id), 0))}
                data-nav-item
              >
                <Icon name="back10" size={24} />
                <span className="btn-label">Recommencer</span>
              </button>
            )}
            <button
              className="btn btn-more btn-icon"
              onClick={() => list.toggle(title.id)}
              title={list.has(title.id) ? "Retirer de ma liste" : "Ajouter à ma liste"}
              aria-label={list.has(title.id) ? "Dans ma liste" : "Ma liste"}
              data-nav-item
            >
              <Icon name={list.has(title.id) ? "check" : "plus"} size={24} />
              <span className="btn-label">{list.has(title.id) ? "Dans ma liste" : "Ma liste"}</span>
            </button>
            <button
              className={`btn btn-more btn-icon${seen ? " is-on" : ""}`}
              onClick={() => markWatched(!seen)}
              disabled={series && !Array.isArray(episodes)}
              title={seen ? "Marquer comme pas vu" : series ? "Marquer toute la série comme vue" : "Marquer comme vu"}
              aria-pressed={seen}
              aria-label={seen ? "Vu" : "Marquer comme vu"}
              data-nav-item
            >
              <Icon name={seen ? "check" : "eye"} size={24} />
              <span className="btn-label">{seen ? "Vu" : "Marquer comme vu"}</span>
            </button>
            {!series && <TechButton tech={tech} />}
          </div>
          {resuming && row && (
            <div className="title-progress">
              <span className="progress-bar">
                <span style={{ width: `${watched(row) * 100}%` }} />
              </span>
              {left > 0 && <span className="muted">Il reste {left} min</span>}
            </div>
          )}
          {sources && <SourcePicker sources={sources} value={choice?.id} onChange={setSourceId} />}
          <div className="title-facts">
            <People label="Distribution" names={title.cast?.slice(0, 6)} />
            <People label={series ? "Création" : "Réalisation"} names={title.directors} />
            {genres.length > 0 && (
              <p>
                <span className="muted">Genres : </span>
                {genres.join(", ")}
              </p>
            )}
          </div>
        </div>
        <div className="hero-side">{soundButton}</div>
      </section>
      <div className="rows over-hero">
        {series && <Episodes title={title} episodes={episodes} progress={progress} onWatched={markWatched} />}
        {similar.length > 0 && <Row row={{ id: "similar", title: "Titres similaires", items: similar }} />}
      </div>
    </article>
  );
}
