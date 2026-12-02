import { useCallback, useEffect, useRef, useState } from "react";
import { api, type BrowseQuery, type Facet, type Genre, type Home, type HomeQuery, type Kind, type ResumeItem, type Title } from "./api";
import { languageName } from "./tracks";
import { Card, ResumeCard } from "./components/Card";
import { EmptyState } from "./components/EmptyState";
import { appVersion, nativePlayer } from "./device";
import { Hero } from "./components/Hero";
import { Row, RowSkeleton } from "./components/Row";
import { useMyList } from "./mylist";
import { useProfile } from "./profile";
import { useWatched } from "./watched";
import { navigate } from "./router";
import { locale, t, tn } from "./i18n";

// Pages déjà chargées : affichage immédiat au retour, rafraîchies après 10 min.
const homeCache = new Map<string, { home: Home; at: number }>();
const HOME_TTL = 10 * 60 * 1000;

export function Browse({ query }: { query: HomeQuery }) {
  const { kind, genre, view } = query;
  const key = `${kind ?? ""}|${genre ?? ""}|${view ?? ""}`;
  const [home, setHome] = useState<Home | null>(() => homeCache.get(key)?.home ?? null);
  const [error, setError] = useState<string>();
  useWatched(true); // marqueurs « Vu » à jour au retour du lecteur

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
      {error && <p className="error pad">{error}</p>}
      {!home && !error && (
        <>
          <div className="hero hero-skeleton" />
          <div className="rows over-hero">
            <RowSkeleton />
            <RowSkeleton />
          </div>
        </>
      )}
      {home?.featured && <Hero title={home.featured} />}
      <div className={`rows${home?.featured ? " over-hero" : ""}`}>
        {home && !kind && !genre && !view && <ContinueRow />}
        {home && !kind && !genre && !view && <BecauseRows />}
        {home?.rows.map((r) => <Row key={r.id} row={r} />)}
        {home && home.rows.length === 0 && <p className="muted pad">{t("Aucun titre ici pour l'instant.")}</p>}
      </div>
    </>
  );
}

/** Filtres des pages Films et Séries, gardés dans l'adresse (?genre=&langue=&periode=&qualite=&tri=). */
export interface CatalogFilters {
  genre?: string;
  lang?: string;
  decade?: string;
  quality?: string;
  sort?: string;
}

/** Libellés des qualités du filtre. */
const QUALITIES: Record<string, string> = { "4k": "4K", dv: "Dolby Vision", hdr: "HDR", atmos: "Dolby Atmos" };

/** Tris de la page, libellés dans la langue courante (appelée au rendu). */
const sorts = () =>
  [
    ["", t("Suggestions")],
    ["added", t("Ajouts récents")],
    ["popular", t("Populaires")],
    ["rating", t("Mieux notés")],
    ["year", t("Les plus récents")],
    ["name", t("De A à Z")],
  ] as const;

function catalogUrl(base: string, f: CatalogFilters) {
  const q = new URLSearchParams();
  if (f.genre) q.set("genre", f.genre);
  if (f.lang) q.set("langue", f.lang);
  if (f.decade) q.set("periode", f.decade);
  if (f.quality) q.set("qualite", f.quality);
  if (f.sort) q.set("tri", f.sort);
  const qs = q.toString();
  return qs ? `${base}?${qs}` : base;
}

/**
 * Page Films ou Séries : rangées façon Netflix (éventuellement d'un genre) ; dès qu'une langue, une période ou un tri
 * est choisi, grille de tous les titres correspondants, chargée par pages au défilement.
 */
export function CatalogPage({ kind, label, base, filters }: { kind: Kind; label: string; base: string; filters: CatalogFilters }) {
  const grid = !!(filters.lang || filters.decade || filters.quality || filters.sort);
  return (
    <>
      <SubHeader label={label} kind={kind} base={base} filters={filters} />
      {grid ? <BrowseGrid query={{ kind, ...filters, sort: filters.sort || "added" }} /> : <Browse query={{ kind, genre: filters.genre }} />}
    </>
  );
}

function SubHeader({ label, kind, base, filters }: { label: string; kind: Kind; base: string; filters: CatalogFilters }) {
  const [genres, setGenres] = useState<Genre[]>([]);
  const [facets, setFacets] = useState<{ languages: Facet[]; decades: Facet[]; qualities: Facet[] }>({ languages: [], decades: [], qualities: [] });

  useEffect(() => {
    const ac = new AbortController();
    api.genres(kind, ac.signal).then(setGenres).catch(() => {});
    return () => ac.abort();
  }, [kind]);
  useEffect(() => {
    const ac = new AbortController();
    api.facets(kind, filters.genre, ac.signal).then(setFacets).catch(() => {});
    return () => ac.abort();
  }, [kind, filters.genre]);

  const set = (patch: Partial<CatalogFilters>) => navigate(catalogUrl(base, { ...filters, ...patch }), { replace: true });
  const any = !!(filters.genre || filters.lang || filters.decade || filters.quality || filters.sort);
  const grid = !!(filters.lang || filters.decade || filters.quality || filters.sort);
  // Valeur choisie absente de la liste (aucun titre pour l'instant) : gardée pour rester affichée.
  const langs = facets.languages.some((l) => l.value === filters.lang) || !filters.lang ? facets.languages : [{ value: filters.lang, count: 0 }, ...facets.languages];

  return (
    <div className="subheader">
      {filters.genre ? (
        <h1>
          <a href={base} onClick={(e) => (e.preventDefault(), navigate(base))}>
            {label}
          </a>
          <span className="crumb">›</span>
          {filters.genre}
        </h1>
      ) : (
        <h1>{label}</h1>
      )}
      <div className="filters" role="group" aria-label={t("Filtres")} data-nav-row>
        <select className="filter" data-nav-item value={filters.genre ?? ""} onChange={(e) => set({ genre: e.target.value || undefined })} aria-label={t("Genre")}>
          <option value="">{t("Tous les genres")}</option>
          {genres.map((g) => (
            <option key={g.name} value={g.name}>
              {g.name}
            </option>
          ))}
          {filters.genre && !genres.some((g) => g.name === filters.genre) && <option value={filters.genre}>{filters.genre}</option>}
        </select>
        <select className="filter" data-nav-item value={filters.lang ?? ""} onChange={(e) => set({ lang: e.target.value || undefined })} aria-label={t("Langue d'origine")}>
          <option value="">{t("Toutes les langues")}</option>
          {langs.map((l) => (
            <option key={l.value} value={l.value}>
              {languageName(l.value)}
            </option>
          ))}
        </select>
        <select className="filter" data-nav-item value={filters.decade ?? ""} onChange={(e) => set({ decade: e.target.value || undefined })} aria-label={t("Période")}>
          <option value="">{t("Toutes les années")}</option>
          {facets.decades.map((d) => (
            <option key={d.value} value={d.value}>
              {t("Années {decade}", { decade: d.value })}
            </option>
          ))}
        </select>
        <select className="filter" data-nav-item value={filters.quality ?? ""} onChange={(e) => set({ quality: e.target.value || undefined })} aria-label={t("Qualité")}>
          <option value="">{t("Toutes les qualités")}</option>
          {facets.qualities.map((q) => (
            <option key={q.value} value={q.value}>
              {QUALITIES[q.value] ?? q.value}
            </option>
          ))}
          {filters.quality && !facets.qualities.some((q) => q.value === filters.quality) && (
            <option value={filters.quality}>{QUALITIES[filters.quality] ?? filters.quality}</option>
          )}
        </select>
        <select className="filter" data-nav-item value={filters.sort || (grid ? "added" : "")} onChange={(e) => set({ sort: e.target.value || undefined })} aria-label={t("Tri")}>
          {/* « Suggestions » (rangées) n'a de sens que sans langue, période ni qualité. */}
          {sorts().filter(([v]) => v || !(filters.lang || filters.decade || filters.quality)).map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
        {any && (
          <button className="filter-reset" data-nav-item onClick={() => navigate(base, { replace: true })}>
            {t("Effacer")}
          </button>
        )}
      </div>
    </div>
  );
}

/** Grille filtrée, chargée par pages de 60 titres quand on approche du bas. */
function BrowseGrid({ query }: { query: BrowseQuery }) {
  const key = JSON.stringify(query);
  const [items, setItems] = useState<Title[]>([]);
  const [total, setTotal] = useState<number | null>(null);
  const [next, setNext] = useState(0);
  const [loading, setLoading] = useState(false);
  const sentinel = useRef<HTMLDivElement>(null);
  useWatched(true);

  const load = useCallback(
    (offset: number, signal?: AbortSignal) => {
      setLoading(true);
      api
        .browse(query, offset, signal)
        .then((r) => {
          setItems((cur) => (offset === 0 ? r.items : [...cur, ...r.items]));
          setTotal(r.total);
          setNext(r.next);
        })
        .catch(() => {})
        .finally(() => !signal?.aborted && setLoading(false));
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [key],
  );

  useEffect(() => {
    const ac = new AbortController();
    setItems([]);
    setTotal(null);
    setNext(0);
    load(0, ac.signal);
    return () => ac.abort();
  }, [load]);

  const more = total !== null && next < total;
  useEffect(() => {
    const el = sentinel.current;
    if (!el || !more || loading) return;
    const io = new IntersectionObserver((e) => e[0].isIntersecting && load(next), { rootMargin: "600px" });
    io.observe(el);
    return () => io.disconnect();
  }, [more, loading, next, load]);

  return (
    <section className="page catalog-grid">
      {total !== null && (
        <p className="muted catalog-count">
          {total === 0 ? t("Aucun titre ne correspond à ces filtres.") : tn(total, "{n} titre", "{n} titres")}
        </p>
      )}
      <Grid items={items} />
      {more && (
        <div ref={sentinel} className="catalog-more">
          <button className="btn btn-more" onClick={() => load(next)} disabled={loading}>
            {loading ? t("Chargement…") : t("Afficher plus")}
          </button>
        </div>
      )}
    </section>
  );
}

function Grid({ items }: { items: Title[] }) {
  return (
    <div className="grid" data-nav-row>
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
        <EmptyState
          kicker={t("Recherche")}
          title={t("Aucun résultat pour « {q} »", { q: q.trim() })}
          text={t("Essayez un autre mot, un acteur ou un réalisateur.")}
          actions={[{ label: t("Effacer la recherche"), onClick: () => navigate("/recherche") }]}
        />
      ) : (
        <Grid items={items ?? []} />
      )}
    </section>
  );
}

/** Rangée « Reprendre » du profil courant, rechargée à chaque retour sur l'accueil (positions à jour). */
function ContinueRow() {
  const profile = useProfile();
  const [items, setItems] = useState<ResumeItem[]>([]);
  useEffect(() => {
    if (!profile) return;
    const ac = new AbortController();
    api
      .continueWatching(profile.id, ac.signal)
      .then(setItems)
      .catch(() => {});
    return () => ac.abort();
  }, [profile]);
  if (!profile || items.length === 0) return null;
  const forget = (id: number) => {
    setItems((cur) => cur.filter((it) => it.title.id !== id));
    api.forgetProgress(profile.id, id).catch(() => {});
  };
  return (
    <Row
      row={{ id: "continue", title: t("Reprendre avec {name}", { name: profile.name }), items: items.map((it) => it.title) }}
      renderItem={(_, i) => <ResumeCard item={items[i]} onForget={() => forget(items[i].title.id)} />}
    />
  );
}

/** Rangées « Parce que vous avez regardé… » du profil courant (ticket #25), sous « Reprendre ». */
function BecauseRows() {
  const profile = useProfile();
  const [rows, setRows] = useState<{ because: Title; items: Title[] }[]>([]);
  useEffect(() => {
    if (!profile) return;
    const ac = new AbortController();
    api
      .recommendations(profile.id, ac.signal)
      .then(setRows)
      .catch(() => {});
    return () => ac.abort();
  }, [profile]);
  return (
    <>
      {rows.map((r) => (
        <Row
          key={r.because.id}
          row={{ id: `because-${r.because.id}`, title: t("Parce que vous avez regardé {name}", { name: r.because.name }), items: r.items }}
        />
      ))}
    </>
  );
}

export function MyListPage() {
  const { ids } = useMyList();
  const profile = useProfile();
  const [items, setItems] = useState<Title[] | null>(null);
  const key = ids.join(",");

  useEffect(() => {
    if (!profile) return;
    const ac = new AbortController();
    api.myList(profile.id, ac.signal).then(setItems).catch(() => {});
    return () => ac.abort();
  }, [profile, key]);

  return (
    <section className="page">
      <h1 className="page-title">{t("Ma liste")}</h1>
      {items && items.length === 0 ? (
        <EmptyState
          kicker={t("Ma liste")}
          title={t("Votre liste est vide")}
          text={t("Ajoutez des films et des séries avec le bouton « + » de leur fiche.")}
          actions={[{ label: t("Parcourir les films"), onClick: () => navigate("/films") }]}
        />
      ) : (
        <Grid items={items ?? []} />
      )}
    </section>
  );
}

export function PersonPage({ name }: { name: string }) {
  const [items, setItems] = useState<Title[] | null>(null);

  useEffect(() => {
    const ac = new AbortController();
    setItems(null);
    api.person(name, ac.signal).then(setItems).catch(() => setItems([]));
    return () => ac.abort();
  }, [name]);

  return (
    <section className="page">
      <h1 className="page-title">
        <span className="muted">{t("Avec")} </span>
        {name}
      </h1>
      {items && items.length === 0 ? <p className="muted">{t("Aucun titre du catalogue.")}</p> : <Grid items={items ?? []} />}
    </section>
  );
}
/** Page « À propos » (maquette, rubrique « À propos ») : version du serveur et de l'application, adresse, lecture. */
export function AboutPage() {
  const [about, setAbout] = useState<{ version: string; commit?: string; built?: string } | null>(null);
  useEffect(() => {
    const ac = new AbortController();
    api.about(ac.signal).then(setAbout).catch(() => setAbout({ version: t("inconnue") }));
    return () => ac.abort();
  }, []);
  const app = appVersion();
  const built = about?.built ? new Date(about.built) : undefined;
  return (
    <section className="page narrow">
      <div className="about">
        <img src="/icons/icon-192.png" width={72} height={72} alt="" />
        <div>
          <span className="brand" /* i18n-ignore : nom du produit */>kinoria</span>
          <dl className="facts">
            <div className="facts-row">
              <dt>{t("Serveur")}</dt>
              <dd>
                {about ? about.version : "…"}
                {about?.commit && !about.version.includes(about.commit) ? ` (${about.commit})` : ""}
                {built && !isNaN(built.getTime()) ? ` · ${built.toLocaleDateString(locale(), { day: "numeric", month: "long", year: "numeric" })}` : ""}
              </dd>
            </div>
            {app && (
              <div className="facts-row">
                <dt>{t("Application")}</dt>
                <dd>{app}</dd>
              </div>
            )}
            <div className="facts-row">
              <dt>{t("Adresse")}</dt>
              <dd>{location.origin}</dd>
            </div>
            <div className="facts-row">
              <dt>{t("Mode de lecture")}</dt>
              <dd>{nativePlayer() ? t("Fichier d'origine (lecteur natif)") : t("Dans le navigateur, conversion par le serveur si besoin")}</dd>
            </div>
          </dl>
          <div className="empty-actions">
            <a className="btn btn-more" href="/api/openapi.yaml" target="_blank" rel="noreferrer" data-nav-item>
              {t("Documentation de l'API")}
            </a>
          </div>
        </div>
      </div>
    </section>
  );
}
