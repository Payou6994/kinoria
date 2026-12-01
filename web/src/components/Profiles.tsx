import { useEffect, useState } from "react";
import { api, type Profile } from "../api";
import { Icon } from "../icons";
import { setProfile } from "../profile";

export function Avatar({ profile, size = 32 }: { profile: Profile; size?: number }) {
  return (
    <span className="avatar" style={{ width: size, height: size, background: profile.color, fontSize: size * 0.5 }}>
      {profile.name.slice(0, 1).toUpperCase()}
    </span>
  );
}

/** Écran « Qui regarde ? » : choix, création et suppression des profils. */
export function ProfileGate() {
  const [profiles, setProfiles] = useState<Profile[] | null>(null);
  const [manage, setManage] = useState(false);
  const [adding, setAdding] = useState(false);
  const [confirm, setConfirm] = useState<Profile | null>(null);
  const [name, setName] = useState("");
  const [error, setError] = useState<string>();

  const reload = () =>
    api
      .profiles()
      .then((ps) => {
        setProfiles(ps);
        if (ps.length === 0) setAdding(true);
      })
      .catch((e) => setError(String(e)));

  useEffect(() => {
    void reload();
  }, []);

  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(undefined);
    try {
      const p = await api.createProfile(name);
      setName("");
      setAdding(false);
      setProfile(p);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    }
  };

  const remove = async (p: Profile) => {
    setConfirm(null);
    await api.deleteProfile(p.id).catch((e) => setError(String(e)));
    await reload();
  };

  if (adding) {
    return (
      <div className="gate">
        <form className="gate-form" onSubmit={create}>
          <h1>Ajouter un profil</h1>
          <p className="muted">Chaque profil a sa propre liste et son propre suivi.</p>
          <input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="Nom" maxLength={30} />
          {error && <p className="error" role="alert">{error}</p>}
          <div className="gate-actions">
            <button className="btn btn-play" type="submit" disabled={!name.trim()}>
              Continuer
            </button>
            {profiles && profiles.length > 0 && (
              <button className="btn btn-outline" type="button" onClick={() => setAdding(false)}>
                Annuler
              </button>
            )}
          </div>
        </form>
      </div>
    );
  }

  return (
    <div className="gate">
      <h1>{manage ? "Gérer les profils" : "Qui regarde ?"}</h1>
      <ul className="gate-list" data-nav-row>
        {profiles?.map((p, i) => (
          <li key={p.id}>
            <button
              className="gate-profile"
              data-nav-item
              autoFocus={i === 0}
              onClick={() => (manage ? setConfirm(p) : setProfile(p))}
              aria-label={manage ? `Supprimer ${p.name}` : p.name}
            >
              <Avatar profile={p} size={140} />
              {manage && (
                <span className="gate-delete">
                  <Icon name="close" size={44} />
                </span>
              )}
              <span className="gate-name">{p.name}</span>
            </button>
          </li>
        ))}
        {!manage && (
          <li>
            <button className="gate-profile" data-nav-item onClick={() => setAdding(true)}>
              <span className="avatar avatar-add" style={{ width: 140, height: 140 }}>
                <Icon name="plus" size={64} />
              </span>
              <span className="gate-name">Ajouter</span>
            </button>
          </li>
        )}
      </ul>
      {error && <p className="error" role="alert">{error}</p>}
      {profiles && profiles.length > 0 && (
        <button className="btn btn-outline" onClick={() => setManage((m) => !m)}>
          {manage ? "Terminé" : "Gérer les profils"}
        </button>
      )}
      {confirm && (
        <div className="confirm" role="alertdialog" aria-label="Confirmer la suppression">
          <p>
            Supprimer le profil <strong>{confirm.name}</strong> ? Sa liste et son historique seront perdus.
          </p>
          <div className="gate-actions">
            <button className="btn btn-danger" onClick={() => remove(confirm)}>
              Supprimer
            </button>
            <button className="btn btn-outline" onClick={() => setConfirm(null)}>
              Annuler
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
