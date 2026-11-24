import { useCallback, useEffect, useState } from "react";
import { admin, type AdminStatus, type ServerSettings, type TestResult, type User } from "../api";
import { navigate } from "../router";
import { Field } from "./Auth";

const sections = [
  ["/admin", "Tableau de bord"],
  ["/admin/serveur", "Serveur"],
  ["/admin/comptes", "Comptes"],
] as const;

export function AdminPage({ path, me }: { path: string; me: User }) {
  let body;
  switch (path) {
    case "/admin/serveur":
      body = <ServerSettingsPage />;
      break;
    case "/admin/comptes":
      body = <UsersPage me={me} />;
      break;
    default:
      body = <Dashboard />;
  }
  return (
    <div className="admin">
      <aside className="admin-nav">
        <h1>Administration</h1>
        <nav>
          {sections.map(([to, label]) => (
            <a key={to} href={to} className={path === to ? "active" : ""} onClick={(e) => (e.preventDefault(), navigate(to))}>
              {label}
            </a>
          ))}
        </nav>
      </aside>
      <section className="admin-body">{body}</section>
    </div>
  );
}

const dateFmt = new Intl.DateTimeFormat("fr-FR", { dateStyle: "short", timeStyle: "short" });
const when = (iso?: string) => (iso && !iso.startsWith("0001") ? dateFmt.format(new Date(iso)) : "—");
const num = new Intl.NumberFormat("fr-FR");

function Dashboard() {
  const [s, setS] = useState<AdminStatus | null>(null);
  const [msg, setMsg] = useState<string>();

  const load = useCallback(() => admin.status().then(setS).catch((e) => setMsg(String(e))), []);
  useEffect(() => {
    void load();
    const t = setInterval(load, 5000);
    return () => clearInterval(t);
  }, [load]);

  const sync = async () => {
    setMsg(undefined);
    try {
      await admin.sync();
      setMsg("Synchronisation lancée.");
      setTimeout(load, 800);
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e));
    }
  };

  if (!s) return <p className="muted">Chargement…</p>;
  const phase = s.sync.phase === "tmdb" ? "Enrichissement TMDb" : "Lecture du catalogue Dispatcharr";
  return (
    <>
      <h2 className="admin-title">Tableau de bord</h2>
      {(!s.dispatcharrReady || !s.tmdbReady) && (
        <div className="notice">
          {!s.dispatcharrReady ? "Dispatcharr n'est pas configuré : le catalogue ne peut pas être synchronisé. " : ""}
          {!s.tmdbReady ? "Sans clé TMDb, pas de résumés, logos, bandes-annonces ni Top 10. " : ""}
          <a href="/admin/serveur" onClick={(e) => (e.preventDefault(), navigate("/admin/serveur"))}>
            Configurer le serveur
          </a>
        </div>
      )}
      <div className="stat-grid">
        <div className="stat">
          <span className="stat-label">Films</span>
          <span className="stat-value">{num.format(s.titles.movie)}</span>
        </div>
        <div className="stat">
          <span className="stat-label">Séries</span>
          <span className="stat-value">{num.format(s.titles.series)}</span>
        </div>
        <div className="stat">
          <span className="stat-label">Tendance TMDb</span>
          <span className="stat-small">{s.trending.error ? <span className="error">{s.trending.error}</span> : `mise à jour ${when(s.trending.at)}`}</span>
        </div>
      </div>
      <div className="panel">
        <div className="panel-head">
          <h3>Synchronisation</h3>
          <button className="btn btn-play" onClick={sync} disabled={s.sync.running || !s.dispatcharrReady}>
            Synchroniser maintenant
          </button>
        </div>
        {s.sync.running ? (
          <p>
            <span className="pulse" /> En cours depuis {when(s.sync.started)} : {phase}…
          </p>
        ) : (
          <dl className="facts">
            <dt>Dernière fin</dt>
            <dd>{when(s.sync.finished)}</dd>
            <dt>Résultat</dt>
            <dd>
              {s.sync.error ? (
                <span className="error">{s.sync.error}</span>
              ) : s.sync.finished ? (
                `${num.format(s.sync.movies)} films, ${num.format(s.sync.series)} séries, ${num.format(s.sync.excluded)} exclus`
              ) : (
                "aucune synchronisation depuis le démarrage"
              )}
            </dd>
            <dt>Fréquence</dt>
            <dd>toutes les {s.syncIntervalMin >= 60 ? `${s.syncIntervalMin / 60} h` : `${s.syncIntervalMin} min`}</dd>
          </dl>
        )}
        {msg && <p className="muted">{msg}</p>}
      </div>
    </>
  );
}

const intervals = [
  [60, "1 heure"],
  [180, "3 heures"],
  [360, "6 heures"],
  [720, "12 heures"],
  [1440, "24 heures"],
] as const;

const languages = [
  ["fr-FR", "Français"],
  ["en-US", "Anglais"],
  ["de-DE", "Allemand"],
  ["es-ES", "Espagnol"],
  ["it-IT", "Italien"],
] as const;

function TestLine({ result }: { result?: TestResult | "pending" }) {
  if (!result) return null;
  if (result === "pending") return <p className="muted">Test en cours…</p>;
  return <p className={result.ok ? "success" : "error"}>{result.ok ? "✓ " : "✗ "}{result.message}</p>;
}

function ServerSettingsPage() {
  const [saved, setSaved] = useState<ServerSettings | null>(null);
  const [url, setUrl] = useState("");
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
  const [tmdbKey, setTmdbKey] = useState("");
  const [language, setLanguage] = useState("fr-FR");
  const [interval, setInterval_] = useState(360);
  const [genres, setGenres] = useState("");
  const [dTest, setDTest] = useState<TestResult | "pending">();
  const [tTest, setTTest] = useState<TestResult | "pending">();
  const [msg, setMsg] = useState<{ ok: boolean; text: string }>();

  const fill = (s: ServerSettings) => {
    setSaved(s);
    setUrl(s.dispatcharrUrl);
    setUser(s.dispatcharrUser);
    setLanguage(s.tmdbLanguage);
    setInterval_(s.syncIntervalMinutes);
    setGenres(s.excludeGenres.join(", "));
    setPassword("");
    setTmdbKey("");
  };

  useEffect(() => {
    admin.settings().then(fill).catch((e) => setMsg({ ok: false, text: String(e) }));
  }, []);

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setMsg(undefined);
    try {
      const s = await admin.saveSettings({
        dispatcharrUrl: url,
        dispatcharrUser: user,
        dispatcharrPassword: password ? password : undefined,
        tmdbKey: tmdbKey ? tmdbKey : undefined,
        tmdbLanguage: language,
        syncIntervalMinutes: interval,
        excludeGenres: genres.split(",").map((g) => g.trim()).filter(Boolean),
      });
      fill(s);
      setMsg({ ok: true, text: "Configuration enregistrée. Une synchronisation démarre si l'accès Dispatcharr ou TMDb a changé." });
    } catch (err) {
      setMsg({ ok: false, text: err instanceof Error ? err.message : String(err) });
    }
  };

  const testD = async () => {
    setDTest("pending");
    setDTest(await admin.testDispatcharr(url, user, password).catch((e) => ({ ok: false, message: String(e) })));
  };
  const testT = async () => {
    setTTest("pending");
    setTTest(await admin.testTmdb(tmdbKey).catch((e) => ({ ok: false, message: String(e) })));
  };

  if (!saved) return <p className="muted">Chargement…</p>;
  return (
    <form onSubmit={save}>
      <h2 className="admin-title">Serveur</h2>

      <div className="panel">
        <h3>Dispatcharr</h3>
        <p className="muted">Source du catalogue (films et séries). L'adresse doit être joignable depuis le serveur Bingarr.</p>
        <div className="form-grid">
          <label className="field">
            <span>Adresse</span>
            <input value={url} onChange={(e) => setUrl(e.target.value)} placeholder="http://192.168.1.10:9191" />
          </label>
          <label className="field">
            <span>Utilisateur</span>
            <input value={user} onChange={(e) => setUser(e.target.value)} autoComplete="off" />
          </label>
          <label className="field">
            <span>Mot de passe</span>
            <input
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder={saved.dispatcharrPasswordSet ? "•••••••• (inchangé)" : ""}
              autoComplete="new-password"
            />
          </label>
        </div>
        <button type="button" className="btn btn-more" onClick={testD}>
          Tester la connexion
        </button>
        <TestLine result={dTest} />
      </div>

      <div className="panel">
        <h3>TMDb</h3>
        <p className="muted">
          Résumés, genres, logos, distribution, bandes-annonces et Top 10. Clé gratuite sur{" "}
          <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noreferrer">
            themoviedb.org
          </a>
          .
        </p>
        <div className="form-grid">
          <label className="field">
            <span>Clé API (v3) ou jeton (v4)</span>
            <input
              type="password"
              value={tmdbKey}
              onChange={(e) => setTmdbKey(e.target.value)}
              placeholder={saved.tmdbKeySet ? "•••••••• (inchangée)" : ""}
              autoComplete="off"
            />
          </label>
          <label className="field">
            <span>Langue des métadonnées</span>
            <select value={language} onChange={(e) => setLanguage(e.target.value)}>
              {languages.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </label>
        </div>
        <button type="button" className="btn btn-more" onClick={testT}>
          Tester la clé
        </button>
        <TestLine result={tTest} />
      </div>

      <div className="panel">
        <h3>Synchronisation</h3>
        <div className="form-grid">
          <label className="field">
            <span>Fréquence</span>
            <select value={interval} onChange={(e) => setInterval_(Number(e.target.value))}>
              {intervals.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
              {!intervals.some(([v]) => v === interval) && <option value={interval}>{interval} min</option>}
            </select>
          </label>
          <label className="field wide">
            <span>Genres exclus (séparés par des virgules)</span>
            <input value={genres} onChange={(e) => setGenres(e.target.value)} placeholder="Reality, Talk, News" />
          </label>
        </div>
      </div>

      {msg && <p className={msg.ok ? "success" : "error"}>{msg.text}</p>}
      <button className="btn btn-play" type="submit">
        Enregistrer
      </button>
    </form>
  );
}

function UsersPage({ me }: { me: User }) {
  const [users, setUsers] = useState<User[]>([]);
  const [msg, setMsg] = useState<{ ok: boolean; text: string }>();
  const [name, setName] = useState("");
  const [pwd, setPwd] = useState("");
  const [isAdmin, setIsAdmin] = useState(false);
  const [resetFor, setResetFor] = useState<number | null>(null);
  const [resetPwd, setResetPwd] = useState("");
  const [deleteFor, setDeleteFor] = useState<User | null>(null);

  const load = useCallback(() => admin.users().then(setUsers).catch((e) => setMsg({ ok: false, text: String(e) })), []);
  useEffect(() => {
    void load();
  }, [load]);

  const run = async (fn: () => Promise<unknown>, ok: string) => {
    setMsg(undefined);
    try {
      await fn();
      setMsg({ ok: true, text: ok });
      await load();
    } catch (e) {
      setMsg({ ok: false, text: e instanceof Error ? e.message : String(e) });
    }
  };

  const create = (e: React.FormEvent) => {
    e.preventDefault();
    void run(async () => {
      await admin.createUser(name, pwd, isAdmin);
      setName("");
      setPwd("");
      setIsAdmin(false);
    }, "Compte créé.");
  };

  return (
    <>
      <h2 className="admin-title">Comptes</h2>
      <div className="panel">
        <table className="table">
          <thead>
            <tr>
              <th>Identifiant</th>
              <th>Rôle</th>
              <th>Profils</th>
              <th>Créé le</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {users.map((u) => (
              <tr key={u.id}>
                <td>
                  {u.username}
                  {u.id === me.id && <span className="muted"> (vous)</span>}
                </td>
                <td>{u.isAdmin ? <span className="chip">Administrateur</span> : "Utilisateur"}</td>
                <td>{u.profiles ?? 0}</td>
                <td>{new Date(u.createdAt * 1000).toLocaleDateString("fr-FR")}</td>
                <td className="row-actions">
                  {u.id !== me.id && (
                    <button className="link" onClick={() => run(() => admin.updateUser(u.id, { isAdmin: !u.isAdmin }), "Rôle modifié.")}>
                      {u.isAdmin ? "Retirer admin" : "Rendre admin"}
                    </button>
                  )}
                  <button className="link" onClick={() => (setResetFor(u.id), setResetPwd(""))}>
                    Nouveau mot de passe
                  </button>
                  {u.id !== me.id && (
                    <button className="link danger" onClick={() => setDeleteFor(u)}>
                      Supprimer
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {resetFor !== null && (
          <form
            className="inline-form"
            onSubmit={(e) => {
              e.preventDefault();
              void run(async () => {
                await admin.updateUser(resetFor, { password: resetPwd });
                setResetFor(null);
              }, "Mot de passe modifié ; les sessions de ce compte ont été fermées.");
            }}
          >
            <Field
              label={`Nouveau mot de passe pour ${users.find((u) => u.id === resetFor)?.username ?? ""}`}
              type="password"
              value={resetPwd}
              onChange={setResetPwd}
              autoComplete="new-password"
              autoFocus
            />
            <button className="btn btn-play" type="submit">
              Enregistrer
            </button>
            <button className="btn btn-more" type="button" onClick={() => setResetFor(null)}>
              Annuler
            </button>
          </form>
        )}
        {deleteFor && (
          <div className="inline-form">
            <p>
              Supprimer le compte <strong>{deleteFor.username}</strong> et ses profils ? C'est définitif.
            </p>
            <button
              className="btn btn-danger"
              onClick={() =>
                void run(async () => {
                  await admin.deleteUser(deleteFor.id);
                  setDeleteFor(null);
                }, "Compte supprimé.")
              }
            >
              Supprimer
            </button>
            <button className="btn btn-more" onClick={() => setDeleteFor(null)}>
              Annuler
            </button>
          </div>
        )}
      </div>

      <form className="panel" onSubmit={create}>
        <h3>Ajouter un compte</h3>
        <div className="form-grid">
          <Field label="Identifiant" value={name} onChange={setName} autoComplete="off" />
          <Field label="Mot de passe (8 caractères minimum)" type="password" value={pwd} onChange={setPwd} autoComplete="new-password" />
          <label className="check">
            <input type="checkbox" checked={isAdmin} onChange={(e) => setIsAdmin(e.target.checked)} /> Administrateur
          </label>
        </div>
        <button className="btn btn-play" type="submit">
          Créer le compte
        </button>
      </form>
      {msg && <p className={msg.ok ? "success" : "error"}>{msg.text}</p>}
    </>
  );
}
