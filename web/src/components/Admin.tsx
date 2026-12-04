import { useCallback, useEffect, useState } from "react";
import { admin, type AdminStatus, type Categories, type Category, type HistoryEntry, type Invite, type Playing, type RelayEvent, type RelayStats, type Rights, type TopItem, type ServerSettings, type TestResult, type User } from "../api";
import { errorText, locale, t, tn } from "../i18n";
import { navigate } from "../router";
import { Field } from "./Auth";
import { SourcesPanel } from "./SourcesPanel";

const sections = () =>
  [
    ["/admin", t("Tableau de bord")],
    ["/admin/serveur", t("Serveur")],
    ["/admin/comptes", t("Comptes")],
    ["/admin/historique", t("Historique")],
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
    case "/admin/historique":
      body = <HistoryPage />;
      break;
    default:
      body = <Dashboard />;
  }
  return (
    <div className="admin">
      <aside className="admin-nav">
        <h1>{t("Administration")}</h1>
        <nav>
          {sections().map(([to, label]) => (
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

const when = (iso?: string) =>
  iso && !iso.startsWith("0001") ? new Intl.DateTimeFormat(locale(), { dateStyle: "short", timeStyle: "short" }).format(new Date(iso)) : "—";
const num = (n: number) => n.toLocaleString(locale());
const dateTime = (ms: number) => new Intl.DateTimeFormat(locale(), { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" }).format(ms);

/** Splits a translated sentence around {name} to insert an element (link, bold text). */
function around(sentence: string, name: string): [string, string] {
  const i = sentence.indexOf(`{${name}}`);
  return i < 0 ? [sentence, ""] : [sentence.slice(0, i), sentence.slice(i + name.length + 2)];
}

/** Playback in progress: who is watching what, on which device; the administrator can stop one. */
function ActivityPanel() {
  const [list, setList] = useState<Playing[] | null>(null);
  const [error, setError] = useState<string>();
  const load = useCallback(() => {
    admin
      .activity()
      .then((l) => (setList(l), setError(undefined)))
      .catch((e) => setError(errorText(e)));
  }, []);
  useEffect(() => {
    load();
    const timer = window.setInterval(load, 5000);
    return () => window.clearInterval(timer);
  }, [load]);

  const stop = async (p: Playing) => {
    try {
      await admin.stopActivity(p.id);
    } catch (e) {
      setError(errorText(e));
    }
    load();
  };

  return (
    <div className="panel">
      <h3>
        {t("Lectures en cours")}
        {list && list.length > 0 ? ` (${list.length})` : ""}
      </h3>
      {error && <p className="error" role="alert">{error}</p>}
      {list?.length === 0 && <p className="muted">{t("Personne ne regarde en ce moment.")}</p>}
      {list && list.length > 0 && (
        <table className="table">
          <thead>
            <tr>
              <th>{t("Qui")}</th>
              <th>{t("Quoi")}</th>
              <th>{t("Appareil")}</th>
              <th>{t("Depuis")}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {list.map((p) => (
              <tr key={p.id}>
                <td>{p.user}</td>
                <td>{p.what}</td>
                <td>
                  {p.device}
                  <div className="muted rights-summary">{p.address}</div>
                </td>
                <td>{sinceText(p.since)}</td>
                <td className="row-actions">
                  <button type="button" className="link danger" onClick={() => void stop(p)}>
                    {t("Arrêter")}
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

/** Hours and minutes ("1 h 05"). */
function hoursMinutes(min: number) {
  return t("{h} h {m}", { h: Math.floor(min / 60), m: String(min % 60).padStart(2, "0") });
}

/** Time elapsed since a date ("3 min", "1 h 20"). */
function sinceText(iso: string) {
  const min = Math.max(0, Math.round((Date.now() - Date.parse(iso)) / 60000));
  if (min < 1) return t("moins d'une minute");
  if (min < 60) return t("{n} min", { n: min });
  return hoursMinutes(min);
}

function kindLabel(kind: string) {
  switch (kind) {
    case "movie":
      return t("Film");
    case "series":
      return t("Série");
    case "live":
      return t("TV");
  }
  return kind;
}

/** Readable duration ("1 h 05", "12 min"). */
function duration(sec: number) {
  const min = Math.round(sec / 60);
  if (min < 1) return t("< 1 min");
  if (min < 60) return t("{n} min", { n: min });
  return hoursMinutes(min);
}

/** Playback history (filterable by account) and most watched titles. */
function HistoryPage() {
  const [users, setUsers] = useState<User[]>([]);
  const [user, setUser] = useState(0);
  const [list, setList] = useState<HistoryEntry[] | null>(null);
  const [days, setDays] = useState(30);
  const [top, setTop] = useState<TopItem[] | null>(null);
  const [error, setError] = useState<string>();

  useEffect(() => {
    admin.users().then(setUsers).catch(() => {});
  }, []);
  useEffect(() => {
    setList(null);
    admin
      .history(user)
      .then(setList)
      .catch((e) => setError(errorText(e)));
  }, [user]);
  useEffect(() => {
    setTop(null);
    admin
      .top(days)
      .then(setTop)
      .catch((e) => setError(errorText(e)));
  }, [days]);

  return (
    <>
      <h2 className="admin-title">{t("Historique")}</h2>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="panel">
        <div className="history-head">
          <h3>{t("Les plus regardés")}</h3>
          <select value={days} onChange={(e) => setDays(Number(e.target.value))} aria-label={t("Période")}>
            <option value={7}>{t("7 derniers jours")}</option>
            <option value={30}>{t("30 derniers jours")}</option>
            <option value={365}>{t("12 derniers mois")}</option>
            <option value={0}>{t("Depuis toujours")}</option>
          </select>
        </div>
        {top?.length === 0 && <p className="muted">{t("Rien encore sur cette période.")}</p>}
        {top && top.length > 0 && (
          <table className="table">
            <thead>
              <tr>
                <th>#</th>
                <th>{t("Titre")}</th>
                <th>{t("Type")}</th>
                <th>{t("Temps regardé")}</th>
                <th>{t("Lectures")}</th>
                <th>{t("Comptes")}</th>
              </tr>
            </thead>
            <tbody>
              {top.map((item, i) => (
                <tr key={`${item.kind}:${item.titleId}:${item.name}`}>
                  <td>{i + 1}</td>
                  <td>{item.name}</td>
                  <td>{kindLabel(item.kind)}</td>
                  <td>{duration(item.seconds)}</td>
                  <td>{item.plays}</td>
                  <td>{item.viewers}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      <div className="panel">
        <div className="history-head">
          <h3>{t("Dernières lectures")}</h3>
          <select value={user} onChange={(e) => setUser(Number(e.target.value))} aria-label={t("Compte")}>
            <option value={0}>{t("Tous les comptes")}</option>
            {users.map((u) => (
              <option key={u.id} value={u.id}>
                {u.username}
              </option>
            ))}
          </select>
        </div>
        {list?.length === 0 && <p className="muted">{t("Aucune lecture enregistrée.")}</p>}
        {list && list.length > 0 && (
          <table className="table">
            <thead>
              <tr>
                <th>{t("Quand")}</th>
                <th>{t("Qui")}</th>
                <th>{t("Quoi")}</th>
                <th>{t("Appareil")}</th>
                <th>{t("Durée")}</th>
              </tr>
            </thead>
            <tbody>
              {list.map((e) => (
                <tr key={e.id}>
                  <td>{dateTime(e.startedAt * 1000)}</td>
                  <td>{e.user}</td>
                  <td>
                    {e.name}
                    {e.detail ? <span className="muted"> · {e.detail}</span> : null}
                    <div className="muted rights-summary">{kindLabel(e.kind)}</div>
                  </td>
                  <td>{e.device}</td>
                  <td>{duration(e.seconds)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </>
  );
}

/** One line of the relay log, in the interface language. */
function relayText(e: RelayEvent): string {
  switch (e.kind) {
    case "reprise":
      return t("{name} : coupure du fournisseur, reprise en {s} s", { name: e.name ?? "", s: e.seconds ?? 0 });
    case "bascule":
      return t("{name} → {other} : bascule, la première version ne répondait plus", { name: e.name ?? "", other: e.other ?? "" });
    case "abandon":
      return t("{name} : abandon après {s} s sans réponse", { name: e.name ?? "", s: e.seconds ?? 0 });
    default:
      return t("Film ou épisode : réponse du fournisseur coupée, reprise");
  }
}

/** Provider relay (mock-up, "Provider relay"): retries, failovers and give-ups since startup. */
function RelayPanel({ relay }: { relay: RelayStats }) {
  const nums: [number, string][] = [
    [relay.resumes, t("Reprises")],
    [relay.fallbacks, t("Bascules")],
    [relay.giveUps, t("Abandons")],
  ];
  return (
    <div className="panel relay">
      <h3>{t("Relais du fournisseur")}</h3>
      <div className="relay-nums">
        {nums.map(([n, label]) => (
          <div className="relay-num" key={label}>
            <b>{n.toLocaleString(locale())}</b>
            <span>{label}</span>
          </div>
        ))}
      </div>
      {relay.events.length > 0 ? (
        <ul className="relay-log">
          {relay.events.map((e, i) => (
            <li key={i}>
              <time dateTime={e.at}>{new Date(e.at).toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit" })}</time>
              <span className={e.kind === "abandon" ? "error" : undefined}>{relayText(e)}</span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="muted">{t("Aucune coupure du fournisseur depuis le démarrage du serveur.")}</p>
      )}
    </div>
  );
}

function Dashboard() {
  const [s, setS] = useState<AdminStatus | null>(null);
  const [msg, setMsg] = useState<string>();

  const load = useCallback(() => admin.status().then(setS).catch((e) => setMsg(errorText(e))), []);
  useEffect(() => {
    void load();
    const timer = setInterval(load, 5000);
    return () => clearInterval(timer);
  }, [load]);

  const sync = async (purge = false) => {
    setMsg(undefined);
    try {
      await admin.sync(purge);
      setMsg(t("Synchronisation lancée."));
      setTimeout(load, 800);
    } catch (e) {
      setMsg(errorText(e));
    }
  };

  if (!s) return <p className="muted" role="status">{t("Chargement…")}</p>;
  const phase = t("Lecture du catalogue du fournisseur");
  const enriched = s.enrich.total - s.enrich.pending;
  const [tvBefore, tvAfter] = around(
    t(
      "Sur une TV Fire OS : installer {app} (Appstore Amazon), l'autoriser dans Paramètres › Ma Fire TV › Options pour les développeurs › Applications de sources inconnues, puis y saisir :",
    ),
    "app",
  );
  return (
    <>
      <h2 className="admin-title">{t("Tableau de bord")}</h2>
      <ActivityPanel />
      {(!s.sourceReady || !s.tmdbReady) && (
        <div className="notice">
          {!s.sourceReady ? t("Aucune source n'est configurée : le catalogue ne peut pas être synchronisé.") + " " : ""}
          {!s.tmdbReady ? t("Sans clé TMDb, pas de résumés, logos, bandes-annonces ni Top 10.") + " " : ""}
          <a href="/admin/serveur" onClick={(e) => (e.preventDefault(), navigate("/admin/serveur"))}>
            {t("Configurer le serveur")}
          </a>
        </div>
      )}
      <div className="stat-grid">
        <div className="stat">
          <span className="stat-label">{t("Films")}</span>
          <span className="stat-value">{num(s.titles.movie)}</span>
        </div>
        <div className="stat">
          <span className="stat-label">{t("Séries")}</span>
          <span className="stat-value">{num(s.titles.series)}</span>
        </div>
        <div className="stat">
          <span className="stat-label">{t("Lectures en cours")}</span>
          <span className="stat-value">
            {s.streams.active}
            {s.streams.max > 0 ? <span className="stat-small"> / {s.streams.max}</span> : null}
          </span>
        </div>
        <div className="stat">
          <span className="stat-label">{t("Fiches TMDb")}</span>
          <span className="stat-value">
            {t("{n} %", { n: s.enrich.total ? Math.floor((enriched / s.enrich.total) * 100) : 0 })}
            <span className="stat-small"> {s.enrich.running && s.enrich.pending > 0 ? t("en cours") : ""}</span>
          </span>
          <span className="stat-small">{t("{done} / {total} titres", { done: num(enriched), total: num(s.enrich.total) })}</span>
        </div>
        <div className="stat">
          <span className="stat-label">{t("Tendance TMDb")}</span>
          <span className="stat-small">
            {s.trending.error ? <span className="error">{s.trending.error}</span> : t("mise à jour {date}", { date: when(s.trending.at) })}
          </span>
        </div>
        {s.transcode && (
          <div className="stat">
            <span className="stat-label">{t("Transcodage GPU")}</span>
            <span className="stat-small">
              {s.transcode.available ? (
                s.transcode.driver ? (
                  t("disponible (pilote {driver})", { driver: s.transcode.driver })
                ) : (
                  t("disponible")
                )
              ) : (
                <span className="error">{s.transcode.message ?? t("indisponible")}</span>
              )}
            </span>
          </div>
        )}
      </div>
      {s.relay && <RelayPanel relay={s.relay} />}
      <div className="panel">
        <h3>{t("Compte du fournisseur")}</h3>
        {s.account?.error ? (
          <p className="error" role="alert">{s.account.error}</p>
        ) : s.account?.summary ? (
          <p>{s.account.summary.charAt(0).toUpperCase() + s.account.summary.slice(1)}</p>
        ) : (
          <p className="muted">{t("État du compte indisponible.")}</p>
        )}
      </div>
      <div className="panel">
        <h3>{t("Application Android")}</h3>
        {s.tvApp ? (
          <>
            <p>
              {tvBefore}
              <strong>{"Downloader"}</strong>
              {tvAfter}
            </p>
            <p className="tv-install-url">{`${location.origin}/kinoria-tv.apk`}</p>
            <p>
              {t(
                "Sur un téléphone ou une tablette Android : ouvrir cette adresse dans le navigateur et autoriser l'installation d'applications provenant de ce navigateur. La même application prend l'interface tactile.",
              )}
            </p>
            <p className="muted">
              {t("Version du {date} · {size} Mo. Au premier lancement, saisir l'adresse du serveur : {url}", {
                date: new Date(s.tvApp.built).toLocaleDateString(locale()),
                size: (s.tvApp.size / 1048576).toLocaleString(locale(), { maximumFractionDigits: 1 }),
                url: location.origin,
              })}
            </p>
          </>
        ) : (
          <p className="muted">{t("Cette installation ne contient pas l'application Android.")}</p>
        )}
      </div>
      <div className="panel">
        <div className="panel-head">
          <h3>{t("Synchronisation")}</h3>
          <button className="btn btn-play" onClick={() => void sync()} disabled={s.sync.running || !s.sourceReady}>
            {t("Synchroniser maintenant")}
          </button>
        </div>
        {s.sync.running ? (
          <p>
            <span className="pulse" /> {t("En cours depuis {date} : {phase}…", { date: when(s.sync.started), phase })}
          </p>
        ) : (
          <dl className="facts">
            <dt>{t("Dernière fin")}</dt>
            <dd>{when(s.sync.finished)}</dd>
            <dt>{t("Résultat")}</dt>
            <dd>
              {s.sync.error ? (
                <span className="error">{s.sync.error}</span>
              ) : s.sync.finished ? (
                t("{movies} films, {series} séries, {channels} chaînes, {excluded} exclus", {
                  movies: num(s.sync.movies),
                  series: num(s.sync.series),
                  channels: num(s.sync.channels ?? 0),
                  excluded: num(s.sync.excluded),
                })
              ) : (
                t("aucune synchronisation depuis le démarrage")
              )}
            </dd>
            <dt>{t("Fréquence")}</dt>
            <dd>
              {s.syncIntervalMin < 60
                ? t("toutes les {n} min", { n: s.syncIntervalMin })
                : t("toutes les {n} h", { n: s.syncIntervalMin / 60 })}
            </dd>
          </dl>
        )}
        {s.sync.warnings?.map((w) => (
          <p key={w} className="notice">
            {w}
          </p>
        ))}
        {s.sync.purgeHeld && !s.sync.running && (
          <div className="state er" role="alert">
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path d="M12 2 1 21h22L12 2zm1 15h-2v-2h2v2zm0-4h-2V9h2v4z" />
            </svg>
            {t("Si le fournisseur a vraiment retiré ces titres, la prochaine synchronisation peut les supprimer.")}
            <button type="button" onClick={() => void sync(true)}>
              {t("Supprimer quand même")}
            </button>
          </div>
        )}
        {msg && <p className="muted">{msg}</p>}
      </div>
    </>
  );
}

/** Offered sync intervals, in minutes. */
const intervals = [60, 180, 360, 720, 1440] as const;

const languages = () =>
  [
    ["fr-FR", t("Français")],
    ["en-US", t("Anglais")],
    ["de-DE", t("Allemand")],
    ["es-ES", t("Espagnol")],
    ["it-IT", t("Italien")],
  ] as const;

function TestLine({ result }: { result?: TestResult | "pending" }) {
  if (!result) return null;
  if (result === "pending") return <p className="muted">{t("Test en cours…")}</p>;
  return <p className={result.ok ? "success" : "error"} role={result.ok ? "status" : "alert"}>{result.ok ? "✓ " : ""}{result.message}</p>;
}

function ServerSettingsPage() {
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
function BackupPanel() {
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
function categoryGroup(name: string): string {
  const m = name.match(/^\s*[|│┃｜]?\s*([A-Z]{2,4}(?:-[A-Z]{2,4})?)\s*[|│┃｜]/);
  return m ? m[1] : t("Autres");
}

type CatState = { kind: "idle" } | { kind: "loading" } | { kind: "error"; message: string } | ({ kind: "ready" } & Categories);

/**
 * Selection of the provider categories to import, grouped by language or country; all imported by default.
 * `load` reads the categories (by default those of the saved source); without `showCounts`, no title counts
 * (first-run wizard: nothing is synced yet).
 */
export function CategoriesPanel({
  excluded,
  setExcluded,
  load: loadCategories = admin.categories,
  showCounts = true,
  title = t("Catégories importées"),
  intro,
}: {
  excluded: string[];
  setExcluded: (v: string[]) => void;
  load?: () => Promise<Categories>;
  showCounts?: boolean;
  title?: string;
  intro?: string;
}) {
  const [state, setState] = useState<CatState>({ kind: "idle" });
  const [tab, setTab] = useState<"movies" | "series" | "live">("movies");
  const [filter, setFilter] = useState("");
  const [open, setOpen] = useState<string[]>([]);

  const load = () => {
    setState({ kind: "loading" });
    loadCategories()
      .then((c) => setState({ kind: "ready", movies: c.movies, series: c.series, live: c.live ?? [] }))
      .catch((e) => setState({ kind: "error", message: errorText(e) }));
  };
  useEffect(load, []);

  const isOut = (n: string) => excluded.includes(n);
  const setOut = (names: string[], out: boolean) =>
    setExcluded(out ? [...new Set([...excluded, ...names])] : excluded.filter((n) => !names.includes(n)));

  if (state.kind !== "ready") {
    return (
      <div className="panel">
        <h3>{title}</h3>
        {state.kind === "error" ? (
          <>
            <p className="error" role="alert">{state.message}</p>
            <button type="button" className="btn btn-more" onClick={load}>
              {t("Réessayer")}
            </button>
          </>
        ) : (
          <p className="muted">{t("Chargement des catégories du fournisseur…")}</p>
        )}
      </div>
    );
  }

  const cats = state[tab];
  const f = filter.trim().toLowerCase();
  const groups = new Map<string, Category[]>();
  for (const c of cats) {
    if (f && !c.name.toLowerCase().includes(f)) continue;
    const g = categoryGroup(c.name);
    groups.set(g, [...(groups.get(g) ?? []), c]);
  }
  // Largest groups first (imported titles), then by name.
  const ordered = [...groups.entries()].sort(
    ([a, ca], [b, cb]) => cb.reduce((s, c) => s + c.count, 0) - ca.reduce((s, c) => s + c.count, 0) || a.localeCompare(b),
  );
  const outCount = cats.filter((c) => isOut(c.name)).length;

  return (
    <div className="panel">
      <h3>{title}</h3>
      {intro && <p className="muted">{intro}</p>}
      {showCounts && !intro && (
        <p className="muted">
          {t(
            "Décochez ce que vous ne voulez pas (langues, contenus adultes…), puis enregistrez : la synchronisation suivante applique le tri. Le nombre de titres est celui de la dernière synchronisation ; un titre présent dans plusieurs catégories compte dans chacune.",
          )}
        </p>
      )}
      <div className="cat-toolbar">
        <div className="season-tabs" role="tablist" aria-label={t("Type")}>
          {(
            [
              ["movies", t("Films ({n})", { n: state.movies.length })],
              ["series", t("Séries ({n})", { n: state.series.length })],
              ["live", t("TV en direct ({n})", { n: state.live.length })],
            ] as const
          ).map(([v, l]) => (
            <button key={v} type="button" role="tab" aria-selected={tab === v} className={`season-tab${tab === v ? " active" : ""}`} onClick={() => setTab(v)}>
              {l}
            </button>
          ))}
        </div>
        <input className="cat-filter" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={t("Rechercher une catégorie")} />
      </div>
      <p className="cat-summary">
        {tn(outCount, "{n} catégorie exclue sur {total}", "{n} catégories exclues sur {total}", { total: cats.length })}
        {outCount > 0 && <span className="muted"> · {t("« Garder seulement » ne touche que l'onglet affiché")}</span>}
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
                  aria-label={t("Importer le groupe {g}", { g })}
                  checked={kept === list.length}
                  ref={(el) => {
                    if (el) el.indeterminate = kept > 0 && kept < list.length
                  }}
                  onChange={(e) => setOut(names, !e.target.checked)}
                />
                <button type="button" className="cat-group-name" onClick={() => setOpen(expanded ? open.filter((x) => x !== g) : [...open, g])} aria-expanded={expanded}>
                  <strong>{g}</strong>
                  <span className="muted">
                    {t("{kept} / {total} catégories", { kept, total: list.length })}
                    {showCounts && " · "}
                    {showCounts && (tab === "live" ? tn(titles, "{n} chaîne", "{n} chaînes") : tn(titles, "{n} titre", "{n} titres"))}
                  </span>
                </button>
                <button
                  type="button"
                  className="cat-only"
                  title={t("Exclure tous les autres groupes que {g}", { g })}
                  onClick={() => setExcluded([...new Set([...excluded.filter((n) => !names.includes(n)), ...cats.map((c) => c.name).filter((n) => !names.includes(n))])])}
                >
                  {t("Garder seulement")}
                </button>
              </div>
              {expanded && (
                <div className="cat-list">
                  {list.map((c) => (
                    <label key={c.name} className={`cat-item${isOut(c.name) ? " out" : ""}`}>
                      <input type="checkbox" checked={!isOut(c.name)} onChange={(e) => setOut([c.name], !e.target.checked)} />
                      <span>{c.name}</span>
                      <span className="muted">{isOut(c.name) ? t("exclue") : showCounts ? num(c.count) : ""}</span>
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

/** Summary of an account's restrictions (empty if it has none). */
function rightsSummary(r?: Rights): string {
  if (!r) return "";
  const parts: string[] = [];
  const no = [r.noMovies && t("films"), r.noSeries && t("séries"), r.noLive && t("TV en direct")].filter(Boolean);
  if (no.length) parts.push(t("sans {list}", { list: no.join(", ") }));
  if (r.deniedCategories?.length) parts.push(tn(r.deniedCategories.length, "{n} catégorie interdite", "{n} catégories interdites"));
  if (r.maxStreams) parts.push(tn(r.maxStreams, "{n} lecture à la fois", "{n} lectures à la fois"));
  return parts.join(" · ");
}

/** Account permissions: allowed types, forbidden categories, simultaneous streams. */
function RightsEditor({ user, onClose, onSaved }: { user: User; onClose: () => void; onSaved: () => void }) {
  const r = user.rights ?? {};
  const [movies, setMovies] = useState(!r.noMovies);
  const [series, setSeries] = useState(!r.noSeries);
  const [live, setLive] = useState(!r.noLive);
  const [max, setMax] = useState(r.maxStreams ?? 0);
  const [denied, setDenied] = useState<string[]>(r.deniedCategories ?? []);
  const [error, setError] = useState<string>();

  const save = async () => {
    setError(undefined);
    try {
      await admin.updateUser(user.id, {
        rights: { noMovies: !movies, noSeries: !series, noLive: !live, maxStreams: max, deniedCategories: denied },
      });
      onSaved();
    } catch (e) {
      setError(errorText(e));
    }
  };

  return (
    <div className="panel rights-editor">
      <h3>{t("Droits de {name}", { name: user.username })}</h3>
      <div className="rights-kinds">
        <label className="check">
          <input type="checkbox" checked={movies} onChange={(e) => setMovies(e.target.checked)} /> {t("Films")}
        </label>
        <label className="check">
          <input type="checkbox" checked={series} onChange={(e) => setSeries(e.target.checked)} /> {t("Séries")}
        </label>
        <label className="check">
          <input type="checkbox" checked={live} onChange={(e) => setLive(e.target.checked)} /> {t("TV en direct")}
        </label>
        <label className="field rights-max">
          <span>{t("Lectures simultanées")}</span>
          <input type="number" min={0} max={20} value={max} onChange={(e) => setMax(Math.max(0, Math.min(20, Number(e.target.value) || 0)))} />
          <small className="muted">{t("0 : pas de limite propre (celle du serveur s'applique).")}</small>
        </label>
      </div>
      <CategoriesPanel
        excluded={denied}
        setExcluded={setDenied}
        title={t("Catégories autorisées")}
        intro={t(
          "Décochez les catégories du fournisseur que ce compte ne doit pas voir. Un titre reste visible s'il a au moins une version dans une catégorie autorisée.",
        )}
      />
      {error && <p className="error" role="alert">{error}</p>}
      <button className="btn btn-play" onClick={() => void save()}>
        {t("Enregistrer les droits")}
      </button>
      <button className="btn btn-more" onClick={onClose}>
        {t("Annuler")}
      </button>
    </div>
  );
}

/** Invitations: a link to send, which allows creating an account once before it expires. */
function InvitesPanel({ onUsed }: { onUsed: () => void }) {
  const [list, setList] = useState<Invite[]>([]);
  const [note, setNote] = useState("");
  const [days, setDays] = useState(7);
  const [link, setLink] = useState<string>();
  const [copied, setCopied] = useState(false);
  const [error, setError] = useState<string>();

  const load = useCallback(() => {
    admin
      .invites()
      .then((l) => {
        setList(l);
        if (l.some((i) => i.usedAt)) onUsed();
      })
      .catch((e) => setError(errorText(e)));
  }, [onUsed]);
  useEffect(load, [load]);

  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(undefined);
    setCopied(false);
    try {
      const r = await admin.createInvite(note, days);
      setLink(`${location.origin}/invitation/${r.token}`);
      setNote("");
      load();
    } catch (err) {
      setError(errorText(err));
    }
  };

  const copy = async (input: HTMLInputElement | null) => {
    if (!link) return;
    try {
      await navigator.clipboard.writeText(link);
      setCopied(true);
    } catch {
      // Clipboard unavailable (page over HTTP): the link is selected, to be copied by hand.
      input?.select();
    }
  };

  const now = Date.now() / 1000;
  return (
    <form className="panel" onSubmit={create}>
      <h3>{t("Inviter quelqu'un")}</h3>
      <p className="muted">
        {t("Créez un lien et envoyez-le : la personne y choisit son identifiant et son mot de passe. Le lien ne sert qu'une fois et expire.")}
      </p>
      <div className="form-grid">
        <label className="field">
          <span>{t("Pour qui (facultatif)")}</span>
          <input value={note} onChange={(e) => setNote(e.target.value)} maxLength={60} placeholder={t("Ex. : Maman")} />
        </label>
        <label className="field">
          <span>{t("Valable")}</span>
          <select value={days} onChange={(e) => setDays(Number(e.target.value))}>
            {[1, 3, 7, 30].map((d) => (
              <option key={d} value={d}>
                {tn(d, "{n} jour", "{n} jours")}
              </option>
            ))}
          </select>
        </label>
      </div>
      <button className="btn btn-play" type="submit">
        {t("Créer un lien d'invitation")}
      </button>
      {link && (
        <div className="invite-link">
          <input readOnly value={link} onFocus={(e) => e.currentTarget.select()} ref={(el) => void (el && el.select())} />
          <button type="button" className="btn btn-more" onClick={(e) => void copy(e.currentTarget.previousElementSibling as HTMLInputElement)}>
            {copied ? t("Copié") : t("Copier")}
          </button>
          <small className="muted">{t("Ce lien n'est affiché qu'une fois : copiez-le maintenant.")}</small>
        </div>
      )}
      {error && <p className="error" role="alert">{error}</p>}
      {list.length > 0 && (
        <table className="table">
          <thead>
            <tr>
              <th>{t("Pour")}</th>
              <th>{t("Créée le")}</th>
              <th>{t("État")}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {list.map((i) => (
              <tr key={i.id}>
                <td>{i.note || <span className="muted">—</span>}</td>
                <td>{dateTime(i.createdAt * 1000)}</td>
                <td>
                  {i.usedAt ? (
                    t("Utilisée par {who}", { who: i.usedBy || t("un compte supprimé") })
                  ) : i.expiresAt <= now ? (
                    <span className="muted">{t("Expirée")}</span>
                  ) : (
                    t("En attente, jusqu'au {date}", { date: dateTime(i.expiresAt * 1000) })
                  )}
                </td>
                <td className="row-actions">
                  {!i.usedAt && i.expiresAt > now && (
                    <button type="button" className="link danger" onClick={() => void admin.deleteInvite(i.id).then(load)}>
                      {t("Annuler")}
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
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
  const [rightsFor, setRightsFor] = useState<User | null>(null);

  const load = useCallback(() => admin.users().then(setUsers).catch((e) => setMsg({ ok: false, text: errorText(e) })), []);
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
      setMsg({ ok: false, text: errorText(e) });
    }
  };

  const create = (e: React.FormEvent) => {
    e.preventDefault();
    void run(async () => {
      await admin.createUser(name, pwd, isAdmin);
      setName("");
      setPwd("");
      setIsAdmin(false);
    }, t("Compte créé."));
  };

  const [delBefore, delAfter] = around(t("Supprimer le compte {name} et ses profils ? C'est définitif."), "name");
  return (
    <>
      <h2 className="admin-title">{t("Comptes")}</h2>
      <div className="panel">
        <table className="table">
          <thead>
            <tr>
              <th>{t("Identifiant")}</th>
              <th>{t("Rôle")}</th>
              <th>{t("Profils")}</th>
              <th>{t("Créé le")}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {users.map((u) => (
              <tr key={u.id}>
                <td>
                  {u.username}
                  {u.id === me.id && <span className="muted"> {t("(vous)")}</span>}
                </td>
                <td>
                  {u.isAdmin ? <span className="chip">{t("Administrateur")}</span> : t("Utilisateur")}
                  {!u.isAdmin && rightsSummary(u.rights) && <div className="muted rights-summary">{rightsSummary(u.rights)}</div>}
                </td>
                <td>{u.profiles ?? 0}</td>
                <td>{new Date(u.createdAt * 1000).toLocaleDateString(locale())}</td>
                <td className="row-actions">
                  {u.id !== me.id && (
                    <button className="link" onClick={() => run(() => admin.updateUser(u.id, { isAdmin: !u.isAdmin }), t("Rôle modifié."))}>
                      {u.isAdmin ? t("Retirer admin") : t("Rendre admin")}
                    </button>
                  )}
                  {!u.isAdmin && (
                    <button className="link" onClick={() => setRightsFor(u)}>
                      {t("Droits")}
                    </button>
                  )}
                  <button className="link" onClick={() => (setResetFor(u.id), setResetPwd(""))}>
                    {t("Nouveau mot de passe")}
                  </button>
                  {u.id !== me.id && (
                    <button className="link danger" onClick={() => setDeleteFor(u)}>
                      {t("Supprimer")}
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
              }, t("Mot de passe modifié ; les sessions de ce compte ont été fermées."));
            }}
          >
            <Field
              label={t("Nouveau mot de passe pour {name}", { name: users.find((u) => u.id === resetFor)?.username ?? "" })}
              type="password"
              value={resetPwd}
              onChange={setResetPwd}
              autoComplete="new-password"
              autoFocus
            />
            <button className="btn btn-play" type="submit">
              {t("Enregistrer")}
            </button>
            <button className="btn btn-more" type="button" onClick={() => setResetFor(null)}>
              {t("Annuler")}
            </button>
          </form>
        )}
        {deleteFor && (
          <div className="inline-form">
            <p>
              {delBefore}
              <strong>{deleteFor.username}</strong>
              {delAfter}
            </p>
            <button
              className="btn btn-danger"
              onClick={() =>
                void run(async () => {
                  await admin.deleteUser(deleteFor.id);
                  setDeleteFor(null);
                }, t("Compte supprimé."))
              }
            >
              {t("Supprimer")}
            </button>
            <button className="btn btn-more" onClick={() => setDeleteFor(null)}>
              {t("Annuler")}
            </button>
          </div>
        )}
      </div>

      {rightsFor && (
        <RightsEditor
          key={rightsFor.id}
          user={rightsFor}
          onClose={() => setRightsFor(null)}
          onSaved={() => {
            setRightsFor(null);
            void load();
            setMsg({ ok: true, text: t("Droits de {name} enregistrés.", { name: rightsFor.username }) });
          }}
        />
      )}

      <InvitesPanel onUsed={load} />

      <form className="panel" onSubmit={create}>
        <h3>{t("Ajouter un compte")}</h3>
        <div className="form-grid">
          <Field label={t("Identifiant")} value={name} onChange={setName} autoComplete="off" />
          <Field label={t("Mot de passe (8 caractères minimum)")} type="password" value={pwd} onChange={setPwd} autoComplete="new-password" />
          <label className="check">
            <input type="checkbox" checked={isAdmin} onChange={(e) => setIsAdmin(e.target.checked)} /> {t("Administrateur")}
          </label>
        </div>
        <button className="btn btn-play" type="submit">
          {t("Créer le compte")}
        </button>
      </form>
      {msg && <p className={msg.ok ? "success" : "error"}>{msg.text}</p>}
    </>
  );
}
