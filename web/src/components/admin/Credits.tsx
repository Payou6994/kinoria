import { useCallback, useEffect, useState } from "react";
import { admin, api, type CreditsSettings, type CreditsStatus, type Title } from "../../api";
import { errorText, locale, t } from "../../i18n";
import { sinceText } from "./Activity";
import { when } from "./format";

const hours = Array.from({ length: 25 }, (_, h) => h);

/** Gigabytes with one decimal ("1,4 Go"). */
const gigabytes = (bytes: number) =>
  t("{n} Go", { n: (bytes / 2 ** 30).toLocaleString(locale(), { maximumFractionDigits: 1, minimumFractionDigits: bytes > 0 && bytes < 2 ** 30 ? 1 : 0 }) });

/**
 * Credits learned ahead: Kinoria learns the opening and end credits of the series before their episodes are watched,
 * on the provider connection only when it is free. The administrator bounds it, follows it, and puts a series first.
 */
export function CreditsPage() {
  const [status, setStatus] = useState<CreditsStatus | null>(null);
  const [error, setError] = useState<string>();
  const load = useCallback(() => {
    admin
      .credits()
      .then((s) => (setStatus(s), setError(undefined)))
      .catch((e) => setError(errorText(e)));
  }, []);
  useEffect(() => {
    load();
    const timer = window.setInterval(load, 10000);
    return () => window.clearInterval(timer);
  }, [load]);

  if (!status) return error ? <p className="error" role="alert">{error}</p> : <p className="muted" role="status">{t("Chargement…")}</p>;
  return (
    <>
      <h2 className="admin-title">{t("Génériques")}</h2>
      <p className="muted">
        {t(
          "Kinoria apprend à l'avance où commencent et finissent les génériques des séries, pour proposer « Passer le générique » et « Passer les crédits » dès le premier épisode. Il n'utilise la connexion du fournisseur que lorsqu'elle est libre et s'arrête dès qu'une lecture commence.",
        )}
      </p>
      {error && <p className="error" role="alert">{error}</p>}
      <NowPanel status={status} />
      <SettingsPanel settings={status.settings} onSaved={load} />
      <LearnNowPanel status={status} onChange={load} />
      <CensusPanel census={status.census} />
      <LearnedPanel status={status} onChange={load} />
    </>
  );
}

function NowPanel({ status }: { status: CreditsStatus }) {
  const s = status.settings;
  let state: string;
  if (status.current) state = t("Apprend « {name} » depuis {since}.", { name: status.current, since: sinceText(status.since!) });
  else if (!s.enabled) state = t("Désactivé.");
  else if (!status.allowed) state = t("En pause : en dehors des heures prévues.");
  else if (s.budgetGB > 0 && status.used >= s.budgetGB * 2 ** 30) state = t("En pause : le budget du jour est atteint.");
  else state = t("En attente d'une connexion libre ou d'une série à apprendre.");
  return (
    <div className="panel">
      <h3>{t("En ce moment")}</h3>
      <p role="status">{state}</p>
      <p className="muted">
        {s.budgetGB > 0
          ? t("Téléchargé aujourd'hui : {used} sur {budget}.", { used: gigabytes(status.used), budget: gigabytes(s.budgetGB * 2 ** 30) })
          : t("Téléchargé aujourd'hui : {used}.", { used: gigabytes(status.used) })}
      </p>
    </div>
  );
}

/** Census: the figures that tell what the next step of the detection can count on. */
function CensusPanel({ census }: { census: CreditsStatus["census"] }) {
  const hoursHeard = ((census?.heardSeconds ?? 0) / 3600).toLocaleString(locale(), { minimumFractionDigits: 1, maximumFractionDigits: 1 });
  return (
    <div className="panel">
      <h3>{t("Recensement")}</h3>
      <p className="muted">{t("Ce que Kinoria sait des épisodes déjà lus ou appris, pas de tout le catalogue.")}</p>
      <dl className="facts facts-stack">
        <dt>{t("Épisodes à chapitres nommés")}</dt>
        <dd>{(census?.markers.chapters ?? 0).toLocaleString(locale())}</dd>
        <dt>{t("Saisons apprises avec chapitres")}</dt>
        <dd>{t("{n} sur {total}", { n: census?.seasonsChaptered ?? 0, total: census?.seasonsLearned ?? 0 })}</dd>
        <dt>{t("Épisodes écoutés")}</dt>
        <dd>{t("{mkv} en MKV, {other} dans un autre format", { mkv: census?.heard.mkv ?? 0, other: census?.heard.other ?? 0 })}</dd>
        <dt>{t("Son mesuré")}</dt>
        <dd>{t("{n} h", { n: hoursHeard })}</dd>
      </dl>
    </div>
  );
}

function SettingsPanel({ settings, onSaved }: { settings: CreditsSettings; onSaved: () => void }) {
  const [enabled, setEnabled] = useState(settings.enabled);
  const [from, setFrom] = useState(settings.from);
  const [to, setTo] = useState(settings.to);
  const [budget, setBudget] = useState(settings.budgetGB);
  const [msg, setMsg] = useState<{ ok: boolean; text: string }>();

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setMsg(undefined);
    try {
      await admin.saveCreditsSettings({ enabled, from, to, budgetGB: budget });
      setMsg({ ok: true, text: t("Réglages enregistrés.") });
      onSaved();
    } catch (err) {
      setMsg({ ok: false, text: errorText(err) });
    }
  };

  const always = from === to || (from === 0 && to === 24);
  return (
    <form className="panel" onSubmit={save}>
      <h3>{t("Réglages")}</h3>
      <label className="check">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> {t("Apprendre les génériques à l'avance")}
      </label>
      <div className="form-grid">
        <label className="field">
          <span>{t("De")}</span>
          <select value={from} onChange={(e) => setFrom(Number(e.target.value))} disabled={!enabled}>
            {hours.slice(0, 24).map((h) => (
              <option key={h} value={h}>
                {t("{h} h", { h })}
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          <span>{t("À")}</span>
          <select value={to} onChange={(e) => setTo(Number(e.target.value))} disabled={!enabled}>
            {hours.slice(1).map((h) => (
              <option key={h} value={h}>
                {t("{h} h", { h })}
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          <span>{t("Budget par jour (Go)")}</span>
          <input type="number" min={0} max={1000} value={budget} disabled={!enabled} onChange={(e) => setBudget(Math.max(0, Number(e.target.value) || 0))} />
          <small className="muted">{t("0 : sans limite. Une saison sans chapitres demande environ 1,5 Go.")}</small>
        </label>
      </div>
      <p className="muted">{always ? t("À toute heure, quand la connexion est libre.") : t("De {from} h à {to} h, quand la connexion est libre.", { from, to })}</p>
      {msg && <p className={msg.ok ? "success" : "error"}>{msg.text}</p>}
      <button className="btn btn-play" type="submit">
        {t("Enregistrer")}
      </button>
    </form>
  );
}

function LearnNowPanel({ status, onChange }: { status: CreditsStatus; onChange: () => void }) {
  const [q, setQ] = useState("");
  const [found, setFound] = useState<Title[]>([]);
  const [error, setError] = useState<string>();

  useEffect(() => {
    if (q.trim().length < 2) {
      setFound([]);
      return;
    }
    const ctl = new AbortController();
    const timer = window.setTimeout(() => {
      api
        .search(q.trim(), ctl.signal)
        .then((r) => setFound(r.filter((x) => x.kind === "series").slice(0, 8)))
        .catch(() => undefined);
    }, 250);
    return () => (window.clearTimeout(timer), ctl.abort());
  }, [q]);

  const learn = async (id: number) => {
    try {
      await admin.learnCreditsNow(id);
      setQ("");
      onChange();
    } catch (e) {
      setError(errorText(e));
    }
  };

  return (
    <div className="panel">
      <h3>{t("Apprendre maintenant")}</h3>
      <p className="muted">{t("La série passe en premier : elle est apprise dès que la connexion est libre.")}</p>
      <label className="field wide">
        <span>{t("Série")}</span>
        <input type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("Nom de la série")} />
      </label>
      {found.length > 0 && (
        <ul className="credits-found">
          {found.map((s) => (
            <li key={s.id}>
              <span>
                {s.name}
                {s.year ? <span className="muted"> · {s.year}</span> : null}
              </span>
              <button type="button" className="link" onClick={() => void learn(s.id)}>
                {t("Apprendre maintenant")}
              </button>
            </li>
          ))}
        </ul>
      )}
      {error && <p className="error" role="alert">{error}</p>}
      {status.queued.length > 0 && (
        <p className="muted">{t("En attente : {names}.", { names: status.queued.map((x) => x.name).join(", ") })}</p>
      )}
    </div>
  );
}

function LearnedPanel({ status, onChange }: { status: CreditsStatus; onChange: () => void }) {
  const [error, setError] = useState<string>();
  const forget = async (id: number) => {
    try {
      await admin.forgetCredits(id);
      onChange();
    } catch (e) {
      setError(errorText(e));
    }
  };
  return (
    <div className="panel">
      <h3>
        {t("Saisons apprises")}
        {status.learned.length > 0 ? ` (${status.learned.length})` : ""}
      </h3>
      {error && <p className="error" role="alert">{error}</p>}
      {status.learned.length === 0 && <p className="muted">{t("Aucune saison apprise pour l'instant.")}</p>}
      {status.learned.length > 0 && (
        <table className="table">
          <thead>
            <tr>
              <th>{t("Série")}</th>
              <th>{t("Saison")}</th>
              <th>{t("Générique de début")}</th>
              <th>{t("Générique de fin")}</th>
              <th>{t("Comment")}</th>
              <th>{t("Le")}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {status.learned.map((l) => (
              <tr key={`${l.id}-${l.season}`}>
                <td>{l.name}</td>
                <td>{l.season}</td>
                <td>{t("{n} sur {total}", { n: l.intro, total: l.episodes })}</td>
                <td>{t("{n} sur {total}", { n: l.credits, total: l.episodes })}</td>
                <td>{l.chaptered ? t("Chapitres") : t("Son et image")}</td>
                <td>{when(l.learnedAt)}</td>
                <td className="row-actions">
                  <button type="button" className="link danger" onClick={() => void forget(l.id)}>
                    {t("Oublier")}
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
