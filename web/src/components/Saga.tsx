import { useEffect, useState } from "react";
import { api, HttpError, img, type Collection } from "../api";
import { t, tn } from "../i18n";
import { Icon } from "../icons";
import { navigate } from "../router";
import { playPath } from "../paths";
import { useWatched } from "../watched";
import { Card } from "./Card";
import { EmptyState, LoadError } from "./EmptyState";

/**
 * Page of a movie saga (ticket #235, mockup « Sagas »): name in capitals, number of films and years, overview,
 * « Reprendre » on the first film not watched yet (« Commencer » on the first when none is watched), then every
 * film of the saga in the catalogue, numbered in release order.
 */
export function SagaPage({ id }: { id: number }) {
  const [saga, setSaga] = useState<Collection | null>(null);
  const [error, setError] = useState<unknown>();
  const [attempt, setAttempt] = useState(0);
  const seen = useWatched(true);

  useEffect(() => {
    const ac = new AbortController();
    setSaga(null);
    setError(undefined);
    api
      .collection(id, ac.signal)
      .then((c) => {
        setSaga(c);
        document.title = `${c.name} – Kinoria`;
      })
      .catch((e) => !ac.signal.aborted && setError(e ?? new Error()));
    return () => {
      ac.abort();
      document.title = "Kinoria";
    };
  }, [id, attempt]);

  if (error instanceof HttpError && error.status === 404)
    return (
      <div className="pad">
        <EmptyState
          kicker={t("Introuvable")}
          title={t("Cette saga n'est pas dans le catalogue")}
          actions={[{ label: t("Retour à l'accueil"), onClick: () => navigate("/"), primary: true }]}
        />
      </div>
    );
  if (error !== undefined)
    return (
      <div className="pad">
        <LoadError kicker={t("Saga")} error={error} onRetry={() => setAttempt((n) => n + 1)} />
      </div>
    );
  if (!saga) return <div className="hero hero-skeleton" />;

  const films = saga.titles;
  const years = films.map((f) => f.year).filter((y): y is number => !!y);
  const span = years.length ? (Math.min(...years) === Math.max(...years) ? `${years[0]}` : `${Math.min(...years)} – ${Math.max(...years)}`) : "";
  const started = films.some((f) => seen.has(f.id));
  const next = films.find((f) => !seen.has(f.id)) ?? films[0];
  const backdrop = img(saga.backdrop, "w1280");

  return (
    <>
      <section className="saga-hero" style={backdrop ? { backgroundImage: `linear-gradient(100deg, var(--bg) 35%, rgba(7, 7, 8, 0.55)), url(${backdrop})` } : undefined}>
        <span className="saga-eyebrow">
          {[t("Saga"), tn(films.length, "{n} film", "{n} films"), span].filter(Boolean).join(" · ")}
        </span>
        <h1 className="saga-title">{saga.name}</h1>
        {saga.overview && <p className="saga-overview">{saga.overview}</p>}
        <div className="saga-actions" data-nav-row>
          <button className="btn btn-play" data-nav-item autoFocus onClick={() => navigate(playPath(next.id))}>
            <Icon name="play" size={22} />
            {started ? t("Reprendre : {name}", { name: next.name }) : t("Commencer la saga")}
          </button>
        </div>
      </section>
      <section className="page saga-films">
        <div className="grid" data-nav-row data-nav-grid>
          {films.map((f, i) => (
            <Card key={f.id} title={f} variant="grid" order={i + 1} />
          ))}
        </div>
      </section>
    </>
  );
}
