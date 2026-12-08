import { useCallback, useEffect, useState } from "react";
import { api, auth, type Profile } from "../api";
import { errorText, t } from "../i18n";
import { dateTime } from "./admin/format";

/**
 * « Applications tierces » (ticket #230, mockup « Connexion, invitation et compte »): the account's username, this
 * server's address and one app password per profile, for third-party players set up as « Xtream Codes ». A new
 * password is shown once; « Retirer » revokes it.
 */
export function AppPasswords({ username }: { username: string }) {
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [made, setMade] = useState<Record<number, number>>({});
  const [shown, setShown] = useState<{ profile: string; password: string }>();
  const [copied, setCopied] = useState(false);
  const [error, setError] = useState<string>();

  const load = useCallback(() => {
    Promise.all([api.profiles(), auth.appPasswords()])
      .then(([ps, list]) => {
        setProfiles(ps);
        setMade(Object.fromEntries(list.map((a) => [a.profileId, a.createdAt])));
      })
      .catch((err) => setError(errorText(err)));
  }, []);
  useEffect(load, [load]);

  const create = async (p: Profile) => {
    setError(undefined);
    try {
      const r = await auth.createAppPassword(p.id);
      setShown({ profile: p.name, password: r.password });
      setCopied(false);
      load();
    } catch (err) {
      setError(errorText(err));
    }
  };

  const remove = async (p: Profile) => {
    setError(undefined);
    try {
      await auth.deleteAppPassword(p.id);
      load();
    } catch (err) {
      setError(errorText(err));
    }
  };

  const copy = async (input: HTMLInputElement | null) => {
    if (!shown) return;
    try {
      await navigator.clipboard.writeText(shown.password);
      setCopied(true);
    } catch {
      // Clipboard unavailable (page over HTTP): the password is selected, to be copied by hand.
      input?.select();
    }
  };

  return (
    <div className="panel app-passwords">
      <h2>{t("Applications tierces")}</h2>
      <p className="muted">
        {t(
          "Pour regarder Kinoria dans Infuse, TiviMate ou le lecteur de votre téléviseur : choisissez « Xtream Codes » et saisissez ces informations. Chaque profil a son mot de passe d'application ; le retirer déconnecte les appareils qui s'en servent.",
        )}
      </p>
      <dl className="app-access">
        <dt>{t("Adresse du serveur")}</dt>
        <dd>{location.origin}</dd>
        <dt>{t("Identifiant")}</dt>
        <dd>{username}</dd>
      </dl>
      {shown && (
        <div className="invite-link">
          <input readOnly value={shown.password} aria-label={t("Mot de passe d'application du profil {name}", { name: shown.profile })} ref={(el) => void (el && el.select())} />
          <button type="button" className="btn btn-play" onClick={(e) => void copy(e.currentTarget.previousElementSibling as HTMLInputElement)}>
            {copied ? t("Copié") : t("Copier")}
          </button>
          <button type="button" className="btn btn-outline" onClick={() => setShown(undefined)}>
            {t("Terminé")}
          </button>
          <small className="muted">
            {t("Mot de passe du profil {name}, affiché une seule fois : saisissez-le maintenant dans l'application.", { name: shown.profile })}
          </small>
        </div>
      )}
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      {profiles.length > 0 && (
        <table className="table">
          <thead>
            <tr>
              <th>{t("Profil")}</th>
              <th>{t("Mot de passe d'application")}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {profiles.map((p) => (
              <tr key={p.id}>
                <td>{p.name}</td>
                <td>{made[p.id] ? t("créé le {date}", { date: dateTime(made[p.id] * 1000) }) : <span className="muted">{t("aucun")}</span>}</td>
                <td className="row-actions">
                  {made[p.id] && (
                    <button type="button" className="btn btn-outline" onClick={() => void remove(p)}>
                      {t("Retirer")}
                    </button>
                  )}
                  <button type="button" className="btn btn-outline" onClick={() => void create(p)}>
                    {made[p.id] ? t("Remplacer") : t("Créer")}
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
