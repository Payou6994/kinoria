import { useEffect, useState } from "react";
import { api, genresOf, img, type Title } from "../api";
import { Icon } from "../icons";
import { useMyList } from "../mylist";
import { Row } from "./Row";

export const titlePath = (id: number) => `/titre/${id}`;

export function TitlePage({ id }: { id: number }) {
  const [title, setTitle] = useState<Title | null>(null);
  const [similar, setSimilar] = useState<Title[]>([]);
  const [error, setError] = useState(false);
  const list = useMyList();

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

  const genres = genresOf(title);
  return (
    <article className="title-page">
      <section className="hero title-hero">
        <img className="hero-img" src={img(title.backdrop || title.poster, "original")} alt="" />
        <div className="hero-vignette" />
        <div className="hero-info">
          <h1 className="hero-title">{title.name}</h1>
          <p className="title-meta">
            {title.rating ? <span className="score">★ {title.rating.toFixed(1)}</span> : null}
            {title.year ? <span>{title.year}</span> : null}
            <span className="badge">{title.kind === "series" ? "Série" : "Film"}</span>
          </p>
          <p className="title-synopsis">{title.description || "Pas de résumé disponible."}</p>
          <div className="hero-actions">
            <button className="btn btn-play" disabled title="Lecture : prochaine étape">
              <Icon name="play" size={24} /> Lecture
            </button>
            <button className="btn btn-more" onClick={() => list.toggle(title.id)}>
              <Icon name={list.has(title.id) ? "check" : "plus"} size={24} />
              {list.has(title.id) ? "Dans ma liste" : "Ma liste"}
            </button>
          </div>
          {genres.length > 0 && (
            <p className="title-genres">
              <span className="muted">Genres : </span>
              {genres.join(", ")}
            </p>
          )}
        </div>
      </section>
      <div className="rows over-hero">
        {similar.length > 0 && <Row row={{ id: "similar", title: "Titres similaires", items: similar }} />}
      </div>
    </article>
  );
}
