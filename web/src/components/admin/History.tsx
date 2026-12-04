import { useEffect, useState } from "react";
import { admin, type HistoryEntry, type TopItem, type User } from "../../api";
import { errorText, t } from "../../i18n";
import { kindLabel, duration } from "./Activity";
import { dateTime } from "./format";

export function HistoryPage() {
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
