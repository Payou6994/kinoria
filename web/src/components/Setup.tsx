import { useEffect, useState } from "react";
import { admin, type AdminStatus, type TestResult } from "../api";
import { locale, t, tn } from "../i18n";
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
        xtreamUrl: url,
        xtreamUser: user,
        xtreamPassword: password,
        xtreamUserAgent: cur.xtreamUserAgent,
        maxStreams: cur.maxStreams,
        excludeCategories: excluded,
        versionRules: cur.versionRules,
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

  // Le lien vers themoviedb.org s'insère à la place de {site}.
  const tmdbIntro = t(
    "Résumés, affiches, logos, distribution, bandes-annonces et Top 10 viennent de TMDb. La clé est gratuite sur {site}. Sans elle, Kinoria n'affiche que ce que donne le fournisseur.",
  ).split("{site}");
  const steps = [t("Fournisseur"), "TMDb", t("Catégories"), t("Synchronisation")];
  return (
    <div className="setup">
      <div className={`setup-card${step === 3 ? " wide" : ""}`}>
        <span className="brand auth-brand">kinoria{/* i18n-ignore : marque */}</span>
        <ol className="setup-steps" aria-label={t("Étapes")}>
          {steps.map((s, i) => (
            <li key={s} className={i + 1 === step ? "current" : i + 1 < step ? "done" : ""}>
              {s}
            </li>
          ))}
        </ol>

        {step === 1 && (
          <form onSubmit={testXtream}>
            <h1>{t("Votre fournisseur")}</h1>
            <p className="muted">
              {t(
                "Le compte Xtream Codes de votre abonnement. Kinoria le garde sur le serveur : les appareils qui regardent ne voient jamais ces identifiants.",
              )}
            </p>
            <label className="field">
              <span>{t("Adresse du serveur")}</span>
              <input value={url} onChange={(e) => setUrl(e.target.value)} placeholder={t("http://fournisseur.example:8080")} required autoFocus />
            </label>
            <label className="field">
              <span>{t("Identifiant")}</span>
              <input value={user} onChange={(e) => setUser(e.target.value)} autoComplete="off" required />
            </label>
            <label className="field">
              <span>{t("Mot de passe")}</span>
              <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" required />
            </label>
            <SetupTest result={test} />
            <div className="setup-actions">
              <button className="btn btn-play" type="submit" disabled={test === "pending"}>
                {t("Tester et continuer")}
              </button>
            </div>
          </form>
        )}

        {step === 2 && (
          <form onSubmit={testTmdb}>
            <h1>{t("Fiches des films (TMDb)")}</h1>
            <p className="muted">
              {tmdbIntro[0]}
              <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noreferrer" /* i18n-ignore : adresse */>
                themoviedb.org
              </a>
              {tmdbIntro[1]}
            </p>
            <label className="field">
              <span>{t("Clé API (v3) ou jeton (v4)")}</span>
              <input type="password" value={tmdbKey} onChange={(e) => setTmdbKey(e.target.value)} autoComplete="off" required autoFocus />
            </label>
            <SetupTest result={test} />
            <div className="setup-actions">
              <button className="btn btn-play" type="submit" disabled={test === "pending"}>
                {t("Tester et continuer")}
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
                {t("Passer")}
              </button>
            </div>
          </form>
        )}

        {step === 3 && (
          <>
            <h1>{t("Ce que vous voulez voir")}</h1>
            <p className="muted">
              {t(
                "Votre fournisseur range ses films et séries par langue ou par pays. Gardez seulement ce qui vous intéresse : vous pourrez changer d'avis plus tard dans Administration › Serveur.",
              )}
            </p>
            <CategoriesPanel
              excluded={excluded}
              setExcluded={setExcluded}
              load={() => admin.previewCategories(url, user, password, "")}
              showCounts={false}
            />
            {error && <p className="error" role="alert">{error}</p>}
            <div className="setup-actions">
              <button className="btn btn-play" onClick={finish} disabled={busy}>
                {t("Enregistrer et lancer la synchronisation")}
              </button>
              <button type="button" className="btn btn-more" onClick={() => setStep(2)}>
                {t("Retour")}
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
  if (result === "pending") return <p className="muted">{t("Vérification…")}</p>;
  return <p className={result.ok ? "success" : "error"}>{result.ok ? "✓ " : "✗ "}{result.message}</p>;
}

/** Dernier écran : la première synchronisation, suivie en direct. */
function SetupSync({ onDone }: { onDone: () => void }) {
  const [s, setS] = useState<AdminStatus | null>(null);
  useEffect(() => {
    const load = () => admin.status().then(setS).catch(() => {});
    void load();
    const timer = setInterval(load, 3000);
    return () => clearInterval(timer);
  }, []);
  const syncing = !s || s.sync.running || !s.sync.finished || s.sync.finished.startsWith("0001");
  const enriched = s ? s.enrich.total - s.enrich.pending : 0;
  const num = new Intl.NumberFormat(locale());
  return (
    <>
      <h1>{syncing ? t("Lecture du catalogue…") : t("C'est prêt")}</h1>
      {syncing ? (
        <p className="muted">
          <span className="pulse" /> {t("Kinoria lit le catalogue de votre fournisseur. Cela prend en général une à deux minutes.")}
        </p>
      ) : (
        <>
          <p>
            {t("{movies} et {series} disponibles.", {
              movies: tn(s!.titles.movie, "{n} film", "{n} films"),
              series: tn(s!.titles.series, "{n} série", "{n} séries"),
            })}
          </p>
          {s!.tmdbReady && s!.enrich.total > 0 && (
            <p className="muted">
              {t("Fiches TMDb : {done} / {total}, complétées en arrière-plan en commençant par ce qui s'affiche à l'accueil.", {
                done: num.format(enriched),
                total: num.format(s!.enrich.total),
              })}
            </p>
          )}
          {s!.sync.error && <p className="error" role="alert">{s!.sync.error}</p>}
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
          {t("Commencer")}
        </button>
      </div>
    </>
  );
}
