import { useEffect, useState } from "react";
import { admin, type AdminStatus, type TestResult } from "../api";
import { navigate } from "../router";
import { CategoriesPanel } from "./Admin";

/**
 * Assistant de premier démarrage : fournisseur (compte Xtream), TMDb, catégories, puis première synchronisation.
 * Rien n'est enregistré avant le dernier écran : la première synchronisation applique directement le tri des catégories.
 */
export function SetupWizard({ onDone }: { onDone: () => void }) {
  const [step, setStep] = useState(1);
  const [url, setUrl] = useState("");
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
  const [tmdbKey, setTmdbKey] = useState("");
  const [excluded, setExcluded] = useState<string[]>([]);
  const [test, setTest] = useState<TestResult | "pending">();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  const testXtream = async (e: React.FormEvent) => {
    e.preventDefault();
    setTest("pending");
    const r = await admin.testXtream(url, user, password, "").catch((err) => ({ ok: false, message: String(err) }));
    setTest(r.ok ? undefined : r);
    if (r.ok) setStep(2);
  };

  const testTmdb = async (e: React.FormEvent) => {
    e.preventDefault();
    setTest("pending");
    const r = await admin.testTmdb(tmdbKey).catch((err) => ({ ok: false, message: String(err) }));
    setTest(r.ok ? undefined : r);
    if (r.ok) setStep(3);
  };

  const finish = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const cur = await admin.settings();
      await admin.saveSettings({
        sourceKind: "xtream",
        xtreamUrl: url,
        xtreamUser: user,
        xtreamPassword: password,
        xtreamUserAgent: cur.xtreamUserAgent,
        maxStreams: cur.maxStreams,
        excludeCategories: excluded,
        versionRules: cur.versionRules,
        dispatcharrUrl: cur.dispatcharrUrl,
        dispatcharrUser: cur.dispatcharrUser,
        tmdbKey: tmdbKey ? tmdbKey : undefined,
        tmdbLanguage: cur.tmdbLanguage,
        syncIntervalMinutes: cur.syncIntervalMinutes,
        excludeGenres: cur.excludeGenres,
      });
      setStep(4);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const steps = ["Fournisseur", "TMDb", "Catégories", "Synchronisation"];
  return (
    <div className="setup">
      <div className={`setup-card${step === 3 ? " wide" : ""}`}>
        <span className="brand auth-brand">kinoria</span>
        <ol className="setup-steps" aria-label="Étapes">
          {steps.map((s, i) => (
            <li key={s} className={i + 1 === step ? "current" : i + 1 < step ? "done" : ""}>
              {s}
            </li>
          ))}
        </ol>

        {step === 1 && (
          <form onSubmit={testXtream}>
            <h1>Votre fournisseur</h1>
            <p className="muted">
              Le compte Xtream Codes de votre abonnement. Kinoria le garde sur le serveur : les appareils qui regardent ne voient jamais ces
              identifiants.
            </p>
            <label className="field">
              <span>Adresse du serveur</span>
              <input value={url} onChange={(e) => setUrl(e.target.value)} placeholder="http://fournisseur.example:8080" required autoFocus />
            </label>
            <label className="field">
              <span>Utilisateur</span>
              <input value={user} onChange={(e) => setUser(e.target.value)} autoComplete="off" required />
            </label>
            <label className="field">
              <span>Mot de passe</span>
              <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" required />
            </label>
            <SetupTest result={test} />
            <div className="setup-actions">
              <button className="btn btn-play" type="submit" disabled={test === "pending"}>
                Tester et continuer
              </button>
            </div>
          </form>
        )}

        {step === 2 && (
          <form onSubmit={testTmdb}>
            <h1>Fiches des films (TMDb)</h1>
            <p className="muted">
              Résumés, affiches, logos, distribution, bandes-annonces et Top 10 viennent de TMDb. La clé est gratuite sur{" "}
              <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noreferrer">
                themoviedb.org
              </a>
              . Sans elle, Kinoria n'affiche que ce que donne le fournisseur.
            </p>
            <label className="field">
              <span>Clé API (v3) ou jeton (v4)</span>
              <input type="password" value={tmdbKey} onChange={(e) => setTmdbKey(e.target.value)} autoComplete="off" required autoFocus />
            </label>
            <SetupTest result={test} />
            <div className="setup-actions">
              <button className="btn btn-play" type="submit" disabled={test === "pending"}>
                Tester et continuer
              </button>
              <button
                type="button"
                className="btn btn-more"
                onClick={() => {
                  setTmdbKey("");
                  setTest(undefined);
                  setStep(3);
                }}
              >
                Passer
              </button>
            </div>
          </form>
        )}

        {step === 3 && (
          <>
            <h1>Ce que vous voulez voir</h1>
            <p className="muted">
              Votre fournisseur range ses films et séries par langue ou par pays. Gardez seulement ce qui vous intéresse : vous pourrez changer
              d'avis plus tard dans Administration › Serveur.
            </p>
            <CategoriesPanel
              excluded={excluded}
              setExcluded={setExcluded}
              load={() => admin.previewCategories(url, user, password, "")}
              showCounts={false}
            />
            {error && <p className="error">{error}</p>}
            <div className="setup-actions">
              <button className="btn btn-play" onClick={finish} disabled={busy}>
                Enregistrer et lancer la synchronisation
              </button>
              <button type="button" className="btn btn-more" onClick={() => setStep(2)}>
                Retour
              </button>
            </div>
          </>
        )}

        {step === 4 && <SetupSync onDone={onDone} />}
      </div>
    </div>
  );
}

function SetupTest({ result }: { result?: TestResult | "pending" }) {
  if (!result) return null;
  if (result === "pending") return <p className="muted">Vérification…</p>;
  return <p className={result.ok ? "success" : "error"}>{result.ok ? "✓ " : "✗ "}{result.message}</p>;
}

const num = new Intl.NumberFormat("fr-FR");
const plural = (n: number, one: string, many: string) => `${num.format(n)} ${n > 1 ? many : one}`;

/** Dernier écran : la première synchronisation, suivie en direct. */
function SetupSync({ onDone }: { onDone: () => void }) {
  const [s, setS] = useState<AdminStatus | null>(null);
  useEffect(() => {
    const load = () => admin.status().then(setS).catch(() => {});
    void load();
    const t = setInterval(load, 3000);
    return () => clearInterval(t);
  }, []);
  const syncing = !s || s.sync.running || !s.sync.finished || s.sync.finished.startsWith("0001");
  const enriched = s ? s.enrich.total - s.enrich.pending : 0;
  return (
    <>
      <h1>{syncing ? "Lecture du catalogue…" : "C'est prêt"}</h1>
      {syncing ? (
        <p className="muted">
          <span className="pulse" /> Kinoria lit le catalogue de votre fournisseur. Cela prend en général une à deux minutes.
        </p>
      ) : (
        <>
          <p>
            {plural(s!.titles.movie, "film", "films")} et {plural(s!.titles.series, "série", "séries")} disponibles.
          </p>
          {s!.tmdbReady && s!.enrich.total > 0 && (
            <p className="muted">
              Fiches TMDb : {num.format(enriched)} / {num.format(s!.enrich.total)}, complétées en arrière-plan en commençant par ce qui s'affiche à
              l'accueil.
            </p>
          )}
          {s!.sync.error && <p className="error">{s!.sync.error}</p>}
        </>
      )}
      <div className="setup-actions">
        <button
          className="btn btn-play"
          disabled={syncing}
          onClick={() => {
            onDone();
            navigate("/");
          }}
        >
          Commencer
        </button>
      </div>
    </>
  );
}
