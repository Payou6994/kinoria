import { useEffect, useRef, useState } from "react";
import { api, type Home, type Kind, type Title } from "./api";

type Tab = "home" | Kind;

export default function App() {
  const [tab, setTab] = useState<Tab>("home");
  const [home, setHome] = useState<Home | null>(null);
  const [error, setError] = useState<string>();
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<Title[] | null>(null);
  const [selected, setSelected] = useState<Title | null>(null);

  useEffect(() => {
    const ac = new AbortController();
    setHome(null);
    setError(undefined);
    api
      .home(tab === "home" ? undefined : tab, ac.signal)
      .then(setHome)
      .catch((e) => !ac.signal.aborted && setError(String(e)));
    return () => ac.abort();
  }, [tab]);

  useEffect(() => {
    const q = query.trim();
    if (q.length < 2) {
      setResults(null);
      return;
    }
    const ac = new AbortController();
    const t = setTimeout(() => {
      api.search(q, ac.signal).then(setResults).catch(() => {});
    }, 250);
    return () => {
      clearTimeout(t);
      ac.abort();
    };
  }, [query]);

  return (
    <>
      <header className="topbar">
        <span className="brand">BINGARR</span>
        <nav>
          {(
            [
              ["home", "Accueil"],
              ["movie", "Films"],
              ["series", "Séries"],
            ] as const
          ).map(([k, label]) => (
            <button
              key={k}
              className={tab === k && !results ? "active" : ""}
              onClick={() => {
                setTab(k);
                setQuery("");
              }}
            >
              {label}
            </button>
          ))}
        </nav>
        <input
          className="search"
          type="search"
          placeholder="Titres, séries…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      </header>

      {results ? (
        <section className="grid-page">
          <h2>Résultats pour « {query.trim()} »</h2>
          {results.length === 0 && <p className="muted">Aucun titre trouvé.</p>}
          <div className="grid">
            {results.map((t) => (
              <Card key={t.id} title={t} onOpen={setSelected} />
            ))}
          </div>
        </section>
      ) : (
        <main>
          {error && <p className="error">{error}</p>}
          {!home && !error && <p className="muted pad">Chargement…</p>}
          {home?.featured && <Hero title={home.featured} onOpen={setSelected} />}
          {home?.rows
            .filter((r) => r.items.length > 0)
            .map((r) => (
              <RowView key={r.id} title={r.title} items={r.items} onOpen={setSelected} />
            ))}
          {home && home.rows.every((r) => r.items.length === 0) && (
            <p className="muted pad">Catalogue vide : lance une synchronisation Dispatcharr.</p>
          )}
        </main>
      )}

      {selected && <Details title={selected} onClose={() => setSelected(null)} />}
    </>
  );
}

function Hero({ title, onOpen }: { title: Title; onOpen: (t: Title) => void }) {
  return (
    <section className="hero" style={{ backgroundImage: `url("${title.backdrop || title.poster}")` }}>
      <div className="hero-shade">
        <h1>{title.name}</h1>
        <p className="meta">
          {[title.year, title.genres?.replaceAll(",", " · "), title.rating ? `★ ${title.rating.toFixed(1)}` : null]
            .filter(Boolean)
            .join("  ·  ")}
        </p>
        <p className="synopsis">{title.description}</p>
        <div className="actions">
          <button className="btn primary" disabled title="Lecture : étape suivante">
            ▶ Lecture
          </button>
          <button className="btn" onClick={() => onOpen(title)}>
            ⓘ Plus d'infos
          </button>
        </div>
      </div>
    </section>
  );
}

function RowView({ title, items, onOpen }: { title: string; items: Title[]; onOpen: (t: Title) => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const scroll = (dir: number) => ref.current?.scrollBy({ left: dir * ref.current.clientWidth * 0.9, behavior: "smooth" });
  return (
    <section className="row">
      <h2>{title}</h2>
      <div className="row-wrap">
        <button className="arrow left" aria-label="Précédent" onClick={() => scroll(-1)}>
          ‹
        </button>
        <div className="row-track" ref={ref}>
          {items.map((t) => (
            <Card key={t.id} title={t} onOpen={onOpen} />
          ))}
        </div>
        <button className="arrow right" aria-label="Suivant" onClick={() => scroll(1)}>
          ›
        </button>
      </div>
    </section>
  );
}

function Card({ title, onOpen }: { title: Title; onOpen: (t: Title) => void }) {
  const [broken, setBroken] = useState(!title.poster);
  return (
    <button className="card" onClick={() => onOpen(title)} title={title.name}>
      {broken ? (
        <span className="card-fallback">{title.name}</span>
      ) : (
        <img src={title.poster} alt={title.name} loading="lazy" onError={() => setBroken(true)} />
      )}
    </button>
  );
}

function Details({ title, onClose }: { title: Title; onClose: () => void }) {
  useEffect(() => {
    const k = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", k);
    return () => window.removeEventListener("keydown", k);
  }, [onClose]);
  return (
    <div className="modal-bg" onClick={onClose}>
      <div className="modal" onClick={(e) => e.stopPropagation()} role="dialog" aria-label={title.name}>
        <button className="close" onClick={onClose} aria-label="Fermer">
          ✕
        </button>
        {title.poster && <img className="modal-poster" src={title.poster} alt="" />}
        <div className="modal-body">
          <h2>{title.name}</h2>
          <p className="meta">
            {[title.kind === "movie" ? "Film" : "Série", title.year, title.rating ? `★ ${title.rating.toFixed(1)}` : null]
              .filter(Boolean)
              .join("  ·  ")}
          </p>
          {title.genres && <p className="muted">{title.genres.replaceAll(",", " · ")}</p>}
          <p>{title.description || "Pas de résumé."}</p>
        </div>
      </div>
    </div>
  );
}
