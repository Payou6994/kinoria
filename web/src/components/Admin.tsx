import { useCallback, useEffect, useState } from "react";
import { admin, type AdminStatus, type Category, type ServerSettings, type SourceKind, type TestResult, type User } from "../api";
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
  const sourceName = s.sourceKind === "xtream" ? "Xtream" : "Dispatcharr";
  const phase = `Lecture du catalogue ${sourceName}`;
  const enriched = s.enrich.total - s.enrich.pending;
  return (
    <>
      <h2 className="admin-title">Tableau de bord</h2>
      {(!s.dispatcharrReady || !s.tmdbReady) && (
        <div className="notice">
          {!s.dispatcharrReady ? "Aucune source n'est configurée : le catalogue ne peut pas être synchronisé. " : ""}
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
          <span className="stat-label">Lectures en cours</span>
          <span className="stat-value">
            {s.streams.active}
            {s.streams.max > 0 ? <span className="stat-small"> / {s.streams.max}</span> : null}
          </span>
        </div>
        <div className="stat">
          <span className="stat-label">Fiches TMDb</span>
          <span className="stat-value">
            {s.enrich.total ? Math.floor((enriched / s.enrich.total) * 100) : 0} %
            <span className="stat-small"> {s.enrich.running && s.enrich.pending > 0 ? "en cours" : ""}</span>
          </span>
          <span className="stat-small">
            {num.format(enriched)} / {num.format(s.enrich.total)} titres
          </span>
        </div>
        <div className="stat">
          <span className="stat-label">Tendance TMDb</span>
          <span className="stat-small">{s.trending.error ? <span className="error">{s.trending.error}</span> : `mise à jour ${when(s.trending.at)}`}</span>
        </div>
      </div>
      <div className="panel">
        <h3>Source : {sourceName}</h3>
        {s.sourceKind === "xtream" ? (
          s.account?.error ? (
            <p className="error">{s.account.error}</p>
          ) : s.account?.summary ? (
            <p>{s.account.summary.charAt(0).toUpperCase() + s.account.summary.slice(1)}</p>
          ) : (
            <p className="muted">État du compte indisponible.</p>
          )
        ) : (
          <p className="muted">Dispatcharr compte lui-même les connexions de l'abonnement, TV en direct comprise.</p>
        )}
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
        {s.sync.warnings?.map((w) => (
          <p key={w} className="notice">
            {w}
          </p>
        ))}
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
  const [kind, setKind] = useState<SourceKind>("dispatcharr");
  const [url, setUrl] = useState("");
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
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
  const [dTest, setDTest] = useState<TestResult | "pending">();
  const [xTest, setXTest] = useState<TestResult | "pending">();
  const [tTest, setTTest] = useState<TestResult | "pending">();
  const [msg, setMsg] = useState<{ ok: boolean; text: string }>();
  const [confirmRebuild, setConfirmRebuild] = useState(false);

  const fill = (s: ServerSettings) => {
    setSaved(s);
    setKind(s.sourceKind);
    setUrl(s.dispatcharrUrl);
    setUser(s.dispatcharrUser);
    setXUrl(s.xtreamUrl);
    setXUser(s.xtreamUser);
    setXAgent(s.xtreamUserAgent);
    setMaxStreams(s.maxStreams);
    setExcluded(s.excludeCategories);
    setRules(s.versionRules);
    setLanguage(s.tmdbLanguage);
    setInterval_(s.syncIntervalMinutes);
    setGenres(s.excludeGenres.join(", "));
    setPassword("");
    setXPassword("");
    setTmdbKey("");
  };

  useEffect(() => {
    admin.settings().then(fill).catch((e) => setMsg({ ok: false, text: String(e) }));
  }, []);

  // Changer de type de source, de serveur ou de compte reconstruit le catalogue (identifiants sans rapport).
  const rebuild =
    saved &&
    (kind !== saved.sourceKind ||
      (kind === "xtream" ? xUrl.replace(/\/+$/, "") !== saved.xtreamUrl || xUser.trim() !== saved.xtreamUser : url.replace(/\/+$/, "") !== saved.dispatcharrUrl || user.trim() !== saved.dispatcharrUser));
  const wasConfigured = saved && (saved.sourceKind === "xtream" ? saved.xtreamPasswordSet : saved.dispatcharrPasswordSet);

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setMsg(undefined);
    // Confirmation dans la page (les boîtes de dialogue du navigateur peuvent être bloquées).
    if (rebuild && wasConfigured && !confirmRebuild) {
      setConfirmRebuild(true);
      setMsg({ ok: false, text: "Changer de source reconstruit tout le catalogue : cliquez sur « Confirmer et enregistrer » pour continuer." });
      return;
    }
    setConfirmRebuild(false);
    try {
      const s = await admin.saveSettings({
        sourceKind: kind,
        xtreamUrl: xUrl,
        xtreamUser: xUser,
        xtreamPassword: xPassword ? xPassword : undefined,
        xtreamUserAgent: xAgent,
        maxStreams,
        excludeCategories: excluded,
        versionRules: rules,
        dispatcharrUrl: url,
        dispatcharrUser: user,
        dispatcharrPassword: password ? password : undefined,
        tmdbKey: tmdbKey ? tmdbKey : undefined,
        tmdbLanguage: language,
        syncIntervalMinutes: interval,
        excludeGenres: genres.split(",").map((g) => g.trim()).filter(Boolean),
      });
      fill(s);
      setMsg({ ok: true, text: "Configuration enregistrée. Une synchronisation démarre si la source, les catégories ou TMDb ont changé." });
    } catch (err) {
      setMsg({ ok: false, text: err instanceof Error ? err.message : String(err) });
    }
  };

  const testD = async () => {
    setDTest("pending");
    setDTest(await admin.testDispatcharr(url, user, password).catch((e) => ({ ok: false, message: String(e) })));
  };
  const testX = async () => {
    setXTest("pending");
    setXTest(await admin.testXtream(xUrl, xUser, xPassword, xAgent).catch((e) => ({ ok: false, message: String(e) })));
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
        <h3>Source</h3>
        <p className="muted">D'où viennent les films et les séries. L'adresse doit être joignable depuis le serveur Kinoria.</p>
        <div className="season-tabs source-kind" role="radiogroup" aria-label="Type de source">
          {(
            [
              ["xtream", "Xtream Codes"],
              ["dispatcharr", "Dispatcharr"],
            ] as const
          ).map(([v, l]) => (
            <button key={v} type="button" role="radio" aria-checked={kind === v} className={`season-tab${kind === v ? " active" : ""}`} onClick={() => setKind(v)}>
              {l}
            </button>
          ))}
        </div>
        {kind === "xtream" ? (
          <>
            <p className="muted">
              Compte Xtream de votre fournisseur (ou d'un serveur compatible). Les identifiants restent sur le serveur Kinoria et ne sont jamais
              envoyés aux navigateurs.
            </p>
            <div className="form-grid">
              <label className="field">
                <span>Adresse du serveur</span>
                <input value={xUrl} onChange={(e) => setXUrl(e.target.value)} placeholder="http://fournisseur.example:8080" />
              </label>
              <label className="field">
                <span>Utilisateur</span>
                <input value={xUser} onChange={(e) => setXUser(e.target.value)} autoComplete="off" />
              </label>
              <label className="field">
                <span>Mot de passe</span>
                <input
                  type="password"
                  value={xPassword}
                  onChange={(e) => setXPassword(e.target.value)}
                  placeholder={saved.xtreamPasswordSet ? "•••••••• (inchangé)" : ""}
                  autoComplete="new-password"
                />
              </label>
              <label className="field">
                <span>User-Agent (facultatif)</span>
                <input value={xAgent} onChange={(e) => setXAgent(e.target.value)} placeholder="Kinoria" />
              </label>
            </div>
            <button type="button" className="btn btn-more" onClick={testX}>
              Tester le compte
            </button>
            <TestLine result={xTest} />
          </>
        ) : (
          <>
            <p className="muted">À privilégier si la TV en direct passe aussi par Dispatcharr : il compte les connexions des deux usages.</p>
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
          </>
        )}
        {rebuild && wasConfigured && (
          <p className="notice">Enregistrer cette source reconstruira le catalogue. Ma liste sera rattachée aux nouveaux titres retrouvés.</p>
        )}
        <div className="form-grid">
          <label className="field">
            <span>Lectures simultanées maximum</span>
            <input type="number" min={0} max={20} value={maxStreams} onChange={(e) => setMaxStreams(Math.max(0, Number(e.target.value) || 0))} />
            <small className="muted">
              {kind === "xtream" ? "0 : la limite du compte Xtream." : "0 : aucune limite côté Kinoria (Dispatcharr gère)."}
            </small>
          </label>
        </div>
      </div>

      {kind === "xtream" && saved.sourceKind === "xtream" && saved.xtreamPasswordSet && <CategoriesPanel excluded={excluded} setExcluded={setExcluded} />}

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
          <label className="field wide">
            <span>Étiquettes de version (une règle « motif=ÉTIQUETTE » par ligne)</span>
            <textarea rows={4} value={rules} onChange={(e) => setRules(e.target.value)} spellCheck={false} />
            <small className="muted">
              Le motif est cherché dans la catégorie et le nom de chaque version chez le fournisseur, sans tenir compte des majuscules. Exemple :
              VOSTFR|VOST=VOSTFR
            </small>
          </label>
        </div>
      </div>

      {msg && <p className={msg.ok ? "success" : "error"}>{msg.text}</p>}
      <button className="btn btn-play" type="submit">
        {confirmRebuild ? "Confirmer et enregistrer" : "Enregistrer"}
      </button>
      {confirmRebuild && (
        <button type="button" className="btn btn-more" onClick={() => (setConfirmRebuild(false), setMsg(undefined))}>
          Annuler
        </button>
      )}
    </form>
  );
}

/** Préfixe de langue ou de pays d'une catégorie (« |FR| Drame », « FR | Drame » → « FR ») ; « Autres » sinon. */
function categoryGroup(name: string): string {
  const m = name.match(/^\s*[|│┃｜]?\s*([A-Z]{2,4}(?:-[A-Z]{2,4})?)\s*[|│┃｜]/);
  return m ? m[1] : "Autres";
}

type CatState = { kind: "idle" } | { kind: "loading" } | { kind: "error"; message: string } | { kind: "ready"; movies: Category[]; series: Category[] };

/**
 * Choix des catégories du fournisseur à importer, groupées par langue ou pays ; toutes importées par défaut.
 * `load` lit les catégories (par défaut celles de la source enregistrée) ; sans `showCounts`, pas de nombre de titres
 * (assistant de premier démarrage : rien n'est encore synchronisé).
 */
export function CategoriesPanel({
  excluded,
  setExcluded,
  load: loadCategories = admin.categories,
  showCounts = true,
}: {
  excluded: string[];
  setExcluded: (v: string[]) => void;
  load?: () => Promise<{ movies: Category[]; series: Category[] }>;
  showCounts?: boolean;
}) {
  const [state, setState] = useState<CatState>({ kind: "idle" });
  const [tab, setTab] = useState<"movies" | "series">("movies");
  const [filter, setFilter] = useState("");
  const [open, setOpen] = useState<string[]>([]);

  const load = () => {
    setState({ kind: "loading" });
    loadCategories()
      .then((c) => setState({ kind: "ready", movies: c.movies, series: c.series }))
      .catch((e) => setState({ kind: "error", message: e instanceof Error ? e.message : String(e) }));
  };
  useEffect(load, []);

  const isOut = (n: string) => excluded.includes(n);
  const setOut = (names: string[], out: boolean) =>
    setExcluded(out ? [...new Set([...excluded, ...names])] : excluded.filter((n) => !names.includes(n)));

  if (state.kind !== "ready") {
    return (
      <div className="panel">
        <h3>Catégories importées</h3>
        {state.kind === "error" ? (
          <>
            <p className="error">{state.message}</p>
            <button type="button" className="btn btn-more" onClick={load}>
              Réessayer
            </button>
          </>
        ) : (
          <p className="muted">Chargement des catégories du fournisseur…</p>
        )}
      </div>
    );
  }

  const cats = tab === "movies" ? state.movies : state.series;
  const f = filter.trim().toLowerCase();
  const groups = new Map<string, Category[]>();
  for (const c of cats) {
    if (f && !c.name.toLowerCase().includes(f)) continue;
    const g = categoryGroup(c.name);
    groups.set(g, [...(groups.get(g) ?? []), c]);
  }
  // Les groupes les plus fournis d'abord (titres importés), puis par nom.
  const ordered = [...groups.entries()].sort(
    ([a, ca], [b, cb]) => cb.reduce((s, c) => s + c.count, 0) - ca.reduce((s, c) => s + c.count, 0) || a.localeCompare(b),
  );
  const outCount = cats.filter((c) => isOut(c.name)).length;

  return (
    <div className="panel">
      <h3>Catégories importées</h3>
      {showCounts && (
        <p className="muted">
          Décochez ce que vous ne voulez pas (langues, contenus adultes…), puis enregistrez : la synchronisation suivante applique le tri. Le
          nombre de titres est celui de la dernière synchronisation ; un titre présent dans plusieurs catégories compte dans chacune.
        </p>
      )}
      <div className="cat-toolbar">
        <div className="season-tabs" role="tablist" aria-label="Type">
          {(
            [
              ["movies", `Films (${state.movies.length})`],
              ["series", `Séries (${state.series.length})`],
            ] as const
          ).map(([v, l]) => (
            <button key={v} type="button" role="tab" aria-selected={tab === v} className={`season-tab${tab === v ? " active" : ""}`} onClick={() => setTab(v)}>
              {l}
            </button>
          ))}
        </div>
        <input className="cat-filter" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="Rechercher une catégorie" />
      </div>
      <p className="cat-summary">
        {outCount} catégorie(s) exclue(s) sur {cats.length}
        {outCount > 0 && <span className="muted"> · « Garder seulement » ne touche que l'onglet affiché</span>}
      </p>
      <div className="cat-groups">
        {ordered.map(([g, list]) => {
          const names = list.map((c) => c.name);
          const kept = list.filter((c) => !isOut(c.name)).length;
          const titles = list.reduce((s, c) => s + c.count, 0);
          const expanded = open.includes(g) || !!f;
          return (
            <div key={g} className="cat-group">
              <div className="cat-group-head">
                <input
                  type="checkbox"
                  aria-label={`Importer le groupe ${g}`}
                  checked={kept === list.length}
                  ref={(el) => el && (el.indeterminate = kept > 0 && kept < list.length)}
                  onChange={(e) => setOut(names, !e.target.checked)}
                />
                <button type="button" className="cat-group-name" onClick={() => setOpen(expanded ? open.filter((x) => x !== g) : [...open, g])} aria-expanded={expanded}>
                  <strong>{g}</strong>
                  <span className="muted">
                    {kept} / {list.length} catégories{showCounts ? ` · ${num.format(titles)} titres` : ""}
                  </span>
                </button>
                <button
                  type="button"
                  className="cat-only"
                  title={`Exclure tous les autres groupes que ${g}`}
                  onClick={() => setExcluded([...new Set([...excluded.filter((n) => !names.includes(n)), ...cats.map((c) => c.name).filter((n) => !names.includes(n))])])}
                >
                  Garder seulement
                </button>
              </div>
              {expanded && (
                <div className="cat-list">
                  {list.map((c) => (
                    <label key={c.name} className={`cat-item${isOut(c.name) ? " out" : ""}`}>
                      <input type="checkbox" checked={!isOut(c.name)} onChange={(e) => setOut([c.name], !e.target.checked)} />
                      <span>{c.name}</span>
                      <span className="muted">{isOut(c.name) ? "exclue" : showCounts ? num.format(c.count) : ""}</span>
                    </label>
                  ))}
                </div>
              )}
            </div>
          );
        })}
      </div>
    </div>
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
