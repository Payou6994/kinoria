import { useCallback, useEffect, useState } from "react";
import { admin, type AdminStatus, type RelayEvent, type RelayStats } from "../../api";
import { errorText, locale, t } from "../../i18n";
import { navigate } from "../../router";
import { around, ActivityPanel } from "./Activity";
import { when, num } from "./format";

export function relayText(e: RelayEvent): string {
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
export function RelayPanel({ relay }: { relay: RelayStats }) {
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

export function Dashboard() {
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
          {/* The current plays are listed just above (« Lectures en cours »): here, the connections used. */}
          <span className="stat-label">{t("Connexions utilisées")}</span>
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
      </div>
      {/* Facts that are not counts: a list, not tiles (ticket #252). */}
      <div className="panel">
        <dl className="facts">
          <dt>{t("Tendance TMDb")}</dt>
          <dd>{s.trending.error ? <span className="error">{s.trending.error}</span> : t("mise à jour {date}", { date: when(s.trending.at) })}</dd>
          {s.transcode && (
            <>
              <dt>{t("Transcodage GPU")}</dt>
              <dd>
                {s.transcode.available ? (
                  s.transcode.driver ? (
                    t("disponible (pilote {driver})", { driver: s.transcode.driver })
                  ) : (
                    t("disponible")
                  )
                ) : (
                  <span className="error">{s.transcode.message ?? t("indisponible")}</span>
                )}
              </dd>
            </>
          )}
        </dl>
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
export const intervals = [60, 180, 360, 720, 1440] as const;

export const languages = () =>
  [
    ["fr-FR", t("Français")],
    ["en-US", t("Anglais")],
    ["de-DE", t("Allemand")],
    ["es-ES", t("Espagnol")],
    ["it-IT", t("Italien")],
  ] as const;
