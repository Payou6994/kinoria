import { useCallback, useEffect, useState } from "react";
import { admin, type Playing } from "../../api";
import { errorText, t } from "../../i18n";

/** Splits a translated sentence around {name} to insert an element (link, bold text). */
export function around(sentence: string, name: string): [string, string] {
  const i = sentence.indexOf(`{${name}}`);
  return i < 0 ? [sentence, ""] : [sentence.slice(0, i), sentence.slice(i + name.length + 2)];
}

/** Playback in progress: who is watching what, on which device; the administrator can stop one. */
export function ActivityPanel() {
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
export function hoursMinutes(min: number) {
  return t("{h} h {m}", { h: Math.floor(min / 60), m: String(min % 60).padStart(2, "0") });
}

/** Time elapsed since a date ("3 min", "1 h 20"). */
export function sinceText(iso: string) {
  const min = Math.max(0, Math.round((Date.now() - Date.parse(iso)) / 60000));
  if (min < 1) return t("moins d'une minute");
  if (min < 60) return t("{n} min", { n: min });
  return hoursMinutes(min);
}

export function kindLabel(kind: string) {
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
export function duration(sec: number) {
  const min = Math.round(sec / 60);
  if (min < 1) return t("< 1 min");
  if (min < 60) return t("{n} min", { n: min });
  return hoursMinutes(min);
}

/** Playback history (filterable by account) and most watched titles. */
