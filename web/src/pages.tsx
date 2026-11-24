import { useEffect, useRef, useState } from "react";
import { api, type Genre, type Home, type HomeQuery, type Kind, type Title } from "./api";
import { Card } from "./components/Card";
import { Hero } from "./components/Hero";
import { Row } from "./components/Row";
import { Icon } from "./icons";
import { useMyList } from "./mylist";
import { navigate } from "./router";

// Pages déjà chargées : affichage immédiat au retour, rafraîchies après 10 min.
const homeCache = new Map<string, { home: Home; at: number }>();
const HOME_TTL = 10 * 60 * 1000;

export function Browse({ query, heading }: { query: HomeQuery; heading?: { label: string; kind: Kind; base: string } }) {
  const { kind, genre, view } = query;
  const key = `${kind ?? ""}|${genre ?? ""}|${view ?? ""}`;
  const [home, setHome] = useState<Home | null>(() => homeCache.get(key)?.home ?? null);
  const [error, setError] = useState<string>();

  useEffect(() => {
    const hit = homeCache.get(key);
    if (hit && Date.now() - hit.at < HOME_TTL) {
      setHome(hit.home);
      return;
    }
    const ac = new AbortController();
    setHome(null);
    setError(undefined);
    api
      .home({ kind, genre, view }, ac.signal)
      .then((h) => {
        homeCache.set(key, { home: h, at: Date.now() });
        setHome(h);
      })
      .catch((e) => !ac.signal.aborted && setError(String(e)));
    return () => ac.abort();
  }, [key, kind, genre, view]);

  return (
    <>
      {heading && <SubHeader {...heading} genre={genre} />}
      {error && <p className="error pad">{error}</p>}
      {!home && !error && <div className="hero hero-skeleton" />}
      {home?.featured && <Hero title={home.featured} />}
      <div className={`rows${home?.featured ? " over-hero" : ""}`}>
        {home?.rows.map((r) => <Row key={r.id} row={r} />)}
        {home && home.rows.length === 0 && <p className="muted pad">Aucun titre ici pour l'instant.</p>}
      </div>
    </>
  );
}

function SubHeader({ label, kind, base, genre }: { label: string; kind: Kind; base: string; genre?: string }) {
  const [genres, setGenres] = useState<Genre[]>([]);
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const ac = new AbortController();
    api.genres(kind, ac.signal).then(setGenres).catch(() => {});
    return () => ac.abort();
  }, [kind]);

  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => !ref.current?.contains(e.target as Node) && setOpen(false);
    document.addEventListener("mousedown", close);
    return () => document.removeEventListener("mousedown", close);
  }, [open]);

  return (
    <div className="subheader">
      {genre ? (
        <h1>
          <a href={base} onClick={(e) => (e.preventDefault(), navigate(base))}>
            {label}
          </a>
          <span className="crumb">›</span>
          {genre}
        </h1>
      ) : (
        <h1>{label}</h1>
      )}
      <div className="genre-menu" ref={ref}>
        <button className="genre-btn" onClick={() => setOpen((o) => !o)} aria-expanded={open}>
          Genres <Icon name="down" size={16} />
        </button>
        {open && (
          <ul className="genre-list">
            {genres.map((g) => (
              <li key={g.name}>
                <a
                  href={`${base}?genre=${encodeURIComponent(g.name)}`}
                  onClick={(e) => {
                    e.preventDefault();
                    setOpen(false);
                    navigate(`${base}?genre=${encodeURIComponent(g.name)}`);
                  }}
                >
                  {g.name}
                </a>
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}

function Grid({ items }: { items: Title[] }) {
  return (
    <div className="grid">
      {items.map((t) => (
        <Card key={t.id} title={t} variant="grid" />
      ))}
    </div>
  );
}

export function SearchPage({ q }: { q: string }) {
  const [items, setItems] = useState<Title[] | null>(null);

  useEffect(() => {
    const term = q.trim();
    if (term.length < 2) {
      setItems([]);
      return;
    }
    const ac = new AbortController();
    const t = setTimeout(() => api.search(term, ac.signal).then(setItems).catch(() => {}), 200);
    return () => {
      clearTimeout(t);
      ac.abort();
    };
  }, [q]);

  return (
    <section className="page">
      {items && items.length === 0 && q.trim().length >= 2 ? (
        <p className="muted">Aucun résultat pour « {q.trim()} ». Essayez un autre titre.</p>
      ) : (
        <Grid items={items ?? []} />
      )}
    </section>
  );
}

export function MyListPage() {
  const { ids } = useMyList();
  const [items, setItems] = useState<Title[]>([]);
  const key = ids.join(",");

  useEffect(() => {
    const ac = new AbortController();
    const wanted = key ? key.split(",").map(Number) : [];
    if (wanted.length === 0) setItems([]);
    else api.titles(wanted, ac.signal).then(setItems).catch(() => {});
    return () => ac.abort();
  }, [key]);

  return (
    <section className="page">
      <h1 className="page-title">Ma liste</h1>
      {ids.length === 0 ? (
        <p className="muted">Ajoutez des films et des séries avec le bouton + pour les retrouver ici.</p>
      ) : (
        <Grid items={items} />
      )}
    </section>
  );
}
