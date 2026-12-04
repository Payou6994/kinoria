import { useEffect, useState } from "react";
import { admin, type ServerSettings, type TestResult } from "../../api";
import { errorText, t, tn } from "../../i18n";
import { SourcesPanel } from "../SourcesPanel";
import { around } from "./Activity";
import { intervals, languages } from "./Dashboard";
import { CategoriesPanel } from "./Categories";

export function TestLine({ result }: { result?: TestResult | "pending" }) {
  if (!result) return null;
  if (result === "pending") return <p className="muted">{t("Test en cours…")}</p>;
  return <p className={result.ok ? "success" : "error"} role={result.ok ? "status" : "alert"}>{result.ok ? "✓ " : ""}{result.message}</p>;
}

export function ServerSettingsPage() {
  const [saved, setSaved] = useState<ServerSettings | null>(null);
  const [xUrl, setXUrl] = useState("");
  const [xUser, setXUser] = useState("");
  const [xPassword, setXPassword] = useState("");
  const [xAgent, setXAgent] = useState("");
  const [maxStreams, setMaxStreams] = useState(0);
  const [excluded, setExcluded] = useState<string[]>([]);
  const [rules, setRules] = useState("");
  const [tmdbKey, setTmdbKey] = useState("");
  const [language, setLanguage] = useState("fr-FR");
  const [interval, setInterval_] = useState(360);
  const [genres, setGenres] = useState("");
  const [guideUrl, setGuideUrl] = useState("");
  const [xTest, setXTest] = useState<TestResult | "pending">();
  const [tTest, setTTest] = useState<TestResult | "pending">();
  const [msg, setMsg] = useState<{ ok: boolean; text: string }>();
  const [confirmRebuild, setConfirmRebuild] = useState(false);

  const fill = (s: ServerSettings) => {
    setSaved(s);
    setXUrl(s.xtreamUrl);
    setXUser(s.xtreamUser);
    setXAgent(s.xtreamUserAgent);
    setMaxStreams(s.maxStreams);
    setExcluded(s.excludeCategories);
    setRules(s.versionRules);
    setLanguage(s.tmdbLanguage);
    setInterval_(s.syncIntervalMinutes);
    setGenres(s.excludeGenres.join(", "));
    setGuideUrl(s.guideUrl ?? "");
    setXPassword("");
    setTmdbKey("");
  };

  useEffect(() => {
    admin.settings().then(fill).catch((e) => setMsg({ ok: false, text: errorText(e) }));
  }, []);

  // Changing server or account rebuilds the catalogue (unrelated identifiers).
  const rebuild = saved && (xUrl.replace(/\/+$/, "") !== saved.xtreamUrl || xUser.trim() !== saved.xtreamUser);
  const wasConfigured = saved?.xtreamPasswordSet;

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setMsg(undefined);
    // Confirmation inside the page (browser dialogs may be blocked).
    if (rebuild && wasConfigured && !confirmRebuild) {
      setConfirmRebuild(true);
      setMsg({
        ok: false,
        text: t("Changer de serveur ou de compte reconstruit tout le catalogue : cliquez sur « Confirmer et enregistrer » pour continuer."),
      });
      return;
    }
    setConfirmRebuild(false);
    try {
      const s = await admin.saveSettings({
        xtreamUrl: xUrl,
        xtreamUser: xUser,
        xtreamPassword: xPassword ? xPassword : undefined,
        xtreamUserAgent: xAgent,
        maxStreams,
        excludeCategories: excluded,
        versionRules: rules,
        tmdbKey: tmdbKey ? tmdbKey : undefined,
        tmdbLanguage: language,
        syncIntervalMinutes: interval,
        excludeGenres: genres.split(",").map((g) => g.trim()).filter(Boolean),
        guideUrl,
      });
      fill(s);
      setMsg({ ok: true, text: t("Configuration enregistrée. Une synchronisation démarre si la source, les catégories ou TMDb ont changé.") });
    } catch (err) {
      setMsg({ ok: false, text: errorText(err) });
    }
  };

  const testX = async () => {
    setXTest("pending");
    setXTest(await admin.testXtream(xUrl, xUser, xPassword, xAgent).catch((e) => ({ ok: false, message: errorText(e) })));
  };
  const testT = async () => {
    setTTest("pending");
    setTTest(await admin.testTmdb(tmdbKey).catch((e) => ({ ok: false, message: errorText(e) })));
  };

  if (!saved) return <p className="muted" role="status">{t("Chargement…")}</p>;
  const [tmdbBefore, tmdbAfter] = around(
    t("Résumés, genres, logos, distribution, bandes-annonces et Top 10. Clé gratuite sur {site}."),
    "site",
  );
  return (
    <>
    <form onSubmit={save}>
      <h2 className="admin-title">{t("Serveur")}</h2>

      <div className="panel">
        <h3>{t("Fournisseur")}</h3>
        <p className="muted">{t("D'où viennent les films et les séries. L'adresse doit être joignable depuis le serveur Kinoria.")}</p>
        <p className="muted">
          {t(
            "Compte Xtream de votre fournisseur (ou d'un serveur compatible). Les identifiants restent sur le serveur Kinoria et ne sont jamais envoyés aux navigateurs.",
          )}
        </p>
        <div className="form-grid">
          <label className="field">
            <span>{t("Adresse du serveur")}</span>
            <input value={xUrl} onChange={(e) => setXUrl(e.target.value)} placeholder={t("http://fournisseur.example:8080")} />
          </label>
          <label className="field">
            <span>{t("Identifiant")}</span>
            <input value={xUser} onChange={(e) => setXUser(e.target.value)} autoComplete="off" />
          </label>
          <label className="field">
            <span>{t("Mot de passe")}</span>
            <input
              type="password"
              value={xPassword}
              onChange={(e) => setXPassword(e.target.value)}
              placeholder={saved.xtreamPasswordSet ? t("•••••••• (inchangé)") : ""}
              autoComplete="new-password"
            />
          </label>
          <label className="field">
            <span>{t("User-Agent (facultatif)")}</span>
            <input value={xAgent} onChange={(e) => setXAgent(e.target.value)} placeholder={"Kinoria"} />
          </label>
        </div>
        <button type="button" className="btn btn-more" onClick={testX}>
          {t("Tester le compte")}
        </button>
        <TestLine result={xTest} />
        {rebuild && wasConfigured && (
          <p className="notice">{t("Enregistrer ce compte reconstruira le catalogue. Ma liste sera rattachée aux nouveaux titres retrouvés.")}</p>
        )}
        <div className="form-grid">
          <label className="field">
            <span>{t("Lectures simultanées maximum")}</span>
            <input type="number" min={0} max={20} value={maxStreams} onChange={(e) => setMaxStreams(Math.max(0, Number(e.target.value) || 0))} />
            <small className="muted">{t("0 : la limite du compte Xtream.")}</small>
          </label>
        </div>
      </div>

      {saved.xtreamPasswordSet && <SourcesPanel />}

      {saved.xtreamPasswordSet && <CategoriesPanel excluded={excluded} setExcluded={setExcluded} />}

      <div className="panel">
        <h3>{"TMDb"}</h3>
        <p className="muted">
          {tmdbBefore}
          <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noreferrer">
            {"themoviedb.org"}
          </a>
          {tmdbAfter}
        </p>
        <div className="form-grid">
          <label className="field">
            <span>{t("Clé API (v3) ou jeton (v4)")}</span>
            <input
              type="password"
              value={tmdbKey}
              onChange={(e) => setTmdbKey(e.target.value)}
              placeholder={saved.tmdbKeySet ? t("•••••••• (inchangée)") : ""}
              autoComplete="off"
            />
          </label>
          <label className="field">
            <span>{t("Langue des métadonnées")}</span>
            <select value={language} onChange={(e) => setLanguage(e.target.value)}>
              {languages().map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </label>
        </div>
        <button type="button" className="btn btn-more" onClick={testT}>
          {t("Tester la clé")}
        </button>
        <TestLine result={tTest} />
      </div>

      <div className="panel">
        <h3>{t("Guide des programmes")}</h3>
        <p className="muted">
          {t(
            "Par défaut, le guide du compte Xtream (relu toutes les 12 h). Si celui de votre fournisseur est vide ou incomplet, indiquez ici l'adresse d'un guide XMLTV (fichier .xml ou .xml.gz) : il le remplace, et ses chaînes sont rapprochées des vôtres par identifiant, sinon par nom.",
          )}
        </p>
        <div className="form-grid">
          <label className="field wide">
            <span>{t("Adresse d'un guide XMLTV (facultatif)")}</span>
            <input value={guideUrl} onChange={(e) => setGuideUrl(e.target.value)} placeholder={t("https://exemple.org/guide.xml.gz")} spellCheck={false} />
            <small className="muted">{t("Vide : guide du fournisseur. Un changement relit le guide à la synchronisation suivante.")}</small>
          </label>
        </div>
      </div>

      <div className="panel">
        <h3>{t("Synchronisation")}</h3>
        <div className="form-grid">
          <label className="field">
            <span>{t("Fréquence")}</span>
            <select value={interval} onChange={(e) => setInterval_(Number(e.target.value))}>
              {intervals.map((v) => (
                <option key={v} value={v}>
                  {tn(v / 60, "{n} heure", "{n} heures")}
                </option>
              ))}
              {!intervals.some((v) => v === interval) && <option value={interval}>{t("{n} min", { n: interval })}</option>}
            </select>
          </label>
          <label className="field wide">
            <span>{t("Genres exclus (séparés par des virgules)")}</span>
            <input value={genres} onChange={(e) => setGenres(e.target.value)} placeholder={t("Reality, Talk, News")} />
          </label>
          <label className="field wide">
            <span>{t("Étiquettes de version (une règle « motif=ÉTIQUETTE » par ligne)")}</span>
            <textarea rows={4} value={rules} onChange={(e) => setRules(e.target.value)} spellCheck={false} />
            <small className="muted">
              {t(
                "Le motif est cherché dans la catégorie et le nom de chaque version chez le fournisseur, sans tenir compte des majuscules. Exemple : VOSTFR|VOST=VOSTFR",
              )}
            </small>
          </label>
        </div>
      </div>

      {msg && <p className={msg.ok ? "success" : "error"}>{msg.text}</p>}
      <button className="btn btn-play" type="submit">
        {confirmRebuild ? t("Confirmer et enregistrer") : t("Enregistrer")}
      </button>
      {confirmRebuild && (
        <button type="button" className="btn btn-more" onClick={() => (setConfirmRebuild(false), setMsg(undefined))}>
          {t("Annuler")}
        </button>
      )}
    </form>
    <BackupPanel />
    </>
  );
}

/** Backup of the whole database and restore (replaces all data). */
export function BackupPanel() {
  const [file, setFile] = useState<File | null>(null);
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string }>();

  const restore = async () => {
    if (!file) return;
    setBusy(true);
    setMsg(undefined);
    try {
      const r = await fetch("/api/admin/restore", { method: "POST", body: file, headers: { "Content-Type": "application/octet-stream" } });
      if (!r.ok) throw new Error((await r.text()).trim() || `HTTP ${r.status}`);
      setMsg({ ok: true, text: t("Sauvegarde restaurée. Reconnectez-vous avec un compte de la sauvegarde ; la page va se recharger.") });
      window.setTimeout(() => location.assign("/"), 2500);
    } catch (e) {
      setMsg({ ok: false, text: errorText(e) });
    } finally {
      setBusy(false);
      setConfirm(false);
    }
  };

  return (
    <div className="panel">
      <h3>{t("Sauvegarde")}</h3>
      <p className="muted">
        {t(
          "Une copie complète du serveur : comptes, profils, Ma liste, reprises de lecture, favoris, historique et réglages. Elle contient les identifiants du fournisseur et la clé TMDb : gardez-la en lieu sûr.",
        )}
      </p>
      <a className="btn btn-more" href="/api/admin/backup" download>
        {t("Télécharger une sauvegarde")}
      </a>
      <h3 className="backup-restore-title">{t("Restaurer")}</h3>
      <p className="muted">
        {t(
          "Remplace toutes les données de ce serveur par celles de la sauvegarde (une installation neuve aussi : créez d'abord un administrateur provisoire). Vous serez déconnecté : reconnectez-vous ensuite avec un compte de la sauvegarde.",
        )}
      </p>
      <div className="backup-restore">
        <input type="file" accept=".db,application/octet-stream" aria-label={t("Sauvegarde à restaurer")} onChange={(e) => (setFile(e.target.files?.[0] ?? null), setConfirm(false))} />
        {file && !confirm && (
          <button type="button" className="btn btn-more" onClick={() => setConfirm(true)}>
            {t("Restaurer {name}", { name: file.name })}
          </button>
        )}
        {file && confirm && (
          <>
            <button type="button" className="btn btn-danger" disabled={busy} onClick={() => void restore()}>
              {busy ? t("Restauration…") : t("Confirmer : remplacer toutes les données")}
            </button>
            <button type="button" className="btn btn-more" disabled={busy} onClick={() => setConfirm(false)}>
              {t("Annuler")}
            </button>
          </>
        )}
      </div>
      {msg && <p className={msg.ok ? "success" : "error"}>{msg.text}</p>}
    </div>
  );
}

/** Language or country prefix of a category ("|FR| Drame", "FR | Drame" → "FR"); "Autres" otherwise. */
