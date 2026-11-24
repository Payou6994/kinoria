import { img, type Title } from "../api";
import { Icon } from "../icons";
import { navigate } from "../router";
import { titlePath } from "./Details";

export function Hero({ title }: { title: Title }) {
  const genres = (title.genres ?? "").split(",").filter(Boolean).slice(0, 3);
  return (
    <section className="hero">
      <img className="hero-img" src={img(title.backdrop || title.poster, "original")} alt="" />
      <div className="hero-vignette" />
      <div className="hero-info">
        <h1 className="hero-title">{title.name}</h1>
        <p className="hero-meta">
          {title.kind === "series" ? "Série" : "Film"}
          {title.year ? ` · ${title.year}` : ""}
          {genres.length > 0 && ` · ${genres.join(" · ")}`}
        </p>
        <p className="hero-synopsis">{title.description}</p>
        <div className="hero-actions">
          <button className="btn btn-play" disabled title="Lecture : prochaine étape">
            <Icon name="play" size={24} /> Lecture
          </button>
          <button className="btn btn-more" onClick={() => navigate(titlePath(title.id))}>
            <Icon name="info" size={24} /> Plus d'infos
          </button>
        </div>
      </div>
      {title.rating ? <span className="hero-rating">★ {title.rating.toFixed(1)}</span> : null}
    </section>
  );
}
