import { useCallback, useEffect, useState } from "react";
import { api, genresOf, img, type Title } from "../api";
import { Icon } from "../icons";
import { useMyList } from "../mylist";
import { setParams, useEscape } from "../router";

export function Details({ id }: { id: number }) {
  const [title, setTitle] = useState<Title | null>(null);
  const [similar, setSimilar] = useState<Title[]>([]);
  const [error, setError] = useState(false);
  const list = useMyList();
  const close = useCallback(() => setParams({ t: null }), []);
  useEscape(close);

  useEffect(() => {
    const ac = new AbortController();
    setTitle(null);
    setSimilar([]);
    setError(false);
    api.title(id, ac.signal).then(setTitle).catch(() => !ac.signal.aborted && setError(true));
    api.similar(id, ac.signal).then(setSimilar).catch(() => {});
    document.body.classList.add("modal-open");
    return () => {
      ac.abort();
      document.body.classList.remove("modal-open");
    };
  }, [id]);

  useEffect(() => {
    document.querySelector(".modal-scroll")?.scrollTo({ top: 0 });
  }, [id]);

  return (
    <div className="modal-scroll" onClick={close}>
      <article className="modal" onClick={(e) => e.stopPropagation()} role="dialog" aria-label={title?.name}>
        <button className="modal-close" onClick={close} aria-label="Fermer">
          <Icon name="close" size={22} />
        </button>
        {error && <p className="pad muted">Titre introuvable.</p>}
        {title && (
          <>
            <header className="modal-hero">
              <img src={img(title.backdrop || title.poster, "w1280")} alt="" />
              <div className="modal-hero-fade" />
              <div className="modal-hero-info">
                <h2>{title.name}</h2>
                <div className="modal-actions">
                  <button className="btn btn-play" disabled title="Lecture : prochaine étape">
                    <Icon name="play" size={24} /> Lecture
                  </button>
                  <button
                    className="round big"
                    onClick={() => list.toggle(title.id)}
                    title={list.has(title.id) ? "Retirer de ma liste" : "Ajouter à ma liste"}
                    aria-label={list.has(title.id) ? "Retirer de ma liste" : "Ajouter à ma liste"}
                  >
                    <Icon name={list.has(title.id) ? "check" : "plus"} size={22} />
                  </button>
                </div>
              </div>
            </header>
            <div className="modal-body">
              <div className="modal-main">
                <p className="modal-meta">
                  {title.rating ? <span className="score">★ {title.rating.toFixed(1)}</span> : null}
                  {title.year ? <span>{title.year}</span> : null}
                  <span className="badge">{title.kind === "series" ? "Série" : "Film"}</span>
                </p>
                <p className="modal-synopsis">{title.description || "Pas de résumé disponible."}</p>
              </div>
              <aside className="modal-side">
                {genresOf(title).length > 0 && (
                  <p>
                    <span className="muted">Genres : </span>
                    {genresOf(title).join(", ")}
                  </p>
                )}
              </aside>
            </div>
            {similar.length > 0 && (
              <section className="modal-section">
                <h3>Titres similaires</h3>
                <div className="similar-grid">
                  {similar.map((s) => (
                    <button key={s.id} className="similar" onClick={() => setParams({ t: String(s.id) }, { replace: true })}>
                      <div className="similar-img">
                        {(s.backdrop || s.poster) && (
                          <img src={img(s.backdrop || s.poster, "w500")} alt="" loading="lazy" className={s.backdrop ? "" : "is-poster"} />
                        )}
                        <span className="card-title">{s.name}</span>
                      </div>
                      <div className="similar-body">
                        <p className="modal-meta">
                          {s.rating ? <span className="score">★ {s.rating.toFixed(1)}</span> : null}
                          {s.year ? <span>{s.year}</span> : null}
                        </p>
                        <p className="similar-text">{s.description}</p>
                      </div>
                    </button>
                  ))}
                </div>
              </section>
            )}
          </>
        )}
      </article>
    </div>
  );
}
