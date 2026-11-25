import { Fragment, useEffect, useState } from "react";
import { api, episodeCode, genresOf, img, type Title } from "../api";
import { Icon } from "../icons";
import { useMyList } from "../mylist";
import { personPath, playPath } from "../paths";
import { navigate } from "../router";
import { Episodes, useEpisodes } from "./Episodes";
import { TitleArt, useHeroTrailer } from "./Hero";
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
        document.title = `${t.name} – Bingarr`;
      })
      .catch(() => !ac.signal.aborted && setError(true));
    api.similar(id, ac.signal).then(setSimilar).catch(() => {});
    return () => {
      ac.abort();
      document.title = "Bingarr";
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
  const first = Array.isArray(episodes) ? episodes[0] : undefined;
  const canPlay = !series || !!first;

  return (
    <article className="title-page">
      <section className="hero title-hero" ref={ref} data-nav-row>
        <img className="hero-img fade" src={img(title.backdrop || title.poster, "original")} alt="" onLoad={(e) => e.currentTarget.classList.add("loaded")} />
        {trailer}
        <div className="hero-vignette" />
        <div className="hero-info">
          <TitleArt title={title} className="hero-title" />
          <p className="title-meta">
            {title.new && <span className="new-badge">Nouveau</span>}
            {title.rating ? <span className="score">★ {title.rating.toFixed(1)}</span> : null}
            {title.year ? <span>{title.year}</span> : null}
            <span className="badge">{series ? "Série" : "Film"}</span>
            <TechBadges tech={tech} />
          </p>
          <p className="title-synopsis">{title.description || "Pas de résumé disponible."}</p>
          <div className="hero-actions">
            <button
              className="btn btn-play"
              disabled={!canPlay}
              title={series && first ? `Lecture : ${episodeCode(first)}` : "Lecture"}
              onClick={() => navigate(playPath(title.id, series ? first?.id : undefined))}
              data-nav-item
            >
              <Icon name="play" size={24} /> Lecture{series && first ? ` ${episodeCode(first)}` : ""}
            </button>
            <button className="btn btn-more" onClick={() => list.toggle(title.id)} data-nav-item>
              <Icon name={list.has(title.id) ? "check" : "plus"} size={24} />
              {list.has(title.id) ? "Dans ma liste" : "Ma liste"}
            </button>
            {!series && <TechButton tech={tech} />}
          </div>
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
        {series && <Episodes title={title} episodes={episodes} />}
        {similar.length > 0 && <Row row={{ id: "similar", title: "Titres similaires", items: similar }} />}
      </div>
    </article>
  );
}
