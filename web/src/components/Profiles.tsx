import { useEffect, useRef, useState } from "react";
import { api, type Profile } from "../api";
import { deviceLang, errorText, type Lang, LANGS, t } from "../i18n";
import { Icon } from "../icons";
import { setProfile, useProfile } from "../profile";
import { useBackClose } from "../useBackClose";
import { useFocusTrap } from "../useFocusTrap";

export function Avatar({ profile, size = 32 }: { profile: Profile; size?: number }) {
  return (
    <span className="avatar" style={{ width: size, height: size, background: profile.color, fontSize: size * 0.5 }}>
      {profile.name.slice(0, 1).toUpperCase()}
    </span>
  );
}

/** Interface language choice (mock-up, "Profile and language"): inverted block on the selected language. */
function LangPicker({ value, onChange }: { value: Lang; onChange: (l: Lang) => void }) {
  return (
    <div className="lang-seg" role="radiogroup" aria-label={t("Langue de l'interface")} data-nav-row>
      {LANGS.map((l) => (
        <button
          key={l.id}
          type="button"
          role="radio"
          aria-checked={l.id === value}
          className={l.id === value ? "on" : undefined}
          onClick={() => onChange(l.id)}
          data-nav-item
          lang={l.id}
        >
          {l.name}
        </button>
      ))}
    </div>
  );
}

const KIDS_AGES = [6, 10, 12, 16];

/** Kids profile (mock-up, "Profile and language"): checkbox, then maximum age as an inverted block. */
function KidsPicker({ value, onChange }: { value: number; onChange: (age: number) => void }) {
  return (
    <>
      <label className="check">
        <input type="checkbox" checked={value > 0} onChange={(e) => onChange(e.target.checked ? 10 : 0)} data-nav-item />
        {t("Profil enfant")}
      </label>
      {value > 0 && (
        <>
          <span className="lab">{t("Âge maximal")}</span>
          <div className="lang-seg seg4" role="radiogroup" aria-label={t("Âge maximal")} data-nav-row>
            {KIDS_AGES.map((a) => (
              <button key={a} type="button" role="radio" aria-checked={a === value} className={a === value ? "on" : undefined} onClick={() => onChange(a)} data-nav-item>
                {t("{n} ans", { n: a })}
              </button>
            ))}
          </div>
          <p className="muted">
            {t(
              "Films et séries classés jusqu'à cet âge ; sans classification, seulement les titres « Familial » ou « Enfants ». En direct : chaînes jeunesse. Pas d'administration ; quitter ce profil demande le mot de passe du compte.",
            )}
          </p>
        </>
      )}
    </>
  );
}

/** "Who's watching?" screen: choosing, creating and editing profiles (name, language, kids profile, deletion). */
export function ProfileGate() {
  const current = useProfile();
  const [profiles, setProfiles] = useState<Profile[] | null>(null);
  const [manage, setManage] = useState(false);
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<Profile | null>(null);
  const [confirm, setConfirm] = useState(false);
  useBackClose(confirm, () => setConfirm(false));
  const confirmBox = useRef<HTMLDivElement>(null);
  useFocusTrap(confirmBox, confirm);
  const [name, setName] = useState("");
  const [lang, setLangChoice] = useState<Lang>(deviceLang());
  const [maxAge, setMaxAge] = useState(0);
  const [error, setError] = useState<string>();

  const reload = () =>
    api
      .profiles()
      .then((ps) => {
        setProfiles(ps);
        if (ps.length === 0) setAdding(true);
      })
      .catch((e) => setError(errorText(e)));

  useEffect(() => {
    void reload();
  }, []);

  const message = (err: unknown) => setError(errorText(err));

  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(undefined);
    try {
      const p = await api.createProfile(name, lang, maxAge);
      setName("");
      setAdding(false);
      setProfile(p);
    } catch (err) {
      message(err);
    }
  };

  const open = (p: Profile) => {
    setError(undefined);
    setConfirm(false);
    setName(p.name);
    setLangChoice(p.lang === "fr" || p.lang === "en" ? p.lang : deviceLang());
    setMaxAge(p.maxAge ?? 0);
    setEditing(p);
  };

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!editing) return;
    setError(undefined);
    try {
      const p = await api.updateProfile(editing.id, name, lang, maxAge);
      // Current profile: its new language applies immediately.
      if (current?.id === p.id) setProfile(p);
      setEditing(null);
      setName("");
      await reload();
    } catch (err) {
      message(err);
    }
  };

  const remove = async (p: Profile) => {
    setConfirm(false);
    setEditing(null);
    setName("");
    await api.deleteProfile(p.id).catch(message);
    if (current?.id === p.id) setProfile(null);
    await reload();
  };

  if (adding) {
    return (
      <div className="gate">
        <form className="gate-form" onSubmit={create}>
          <h1>{t("Ajouter un profil")}</h1>
          <p className="muted">{t("Chaque profil a sa propre liste et son propre suivi.")}</p>
          <input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder={t("Nom")} maxLength={30} />
          <span className="lab">{t("Langue de l'interface")}</span>
          <LangPicker value={lang} onChange={setLangChoice} />
          <KidsPicker value={maxAge} onChange={setMaxAge} />
          {error && <p className="error" role="alert">{error}</p>}
          <div className="gate-actions">
            <button className="btn btn-play" type="submit" disabled={!name.trim()}>
              {t("Continuer")}
            </button>
            {profiles && profiles.length > 0 && (
              <button className="btn btn-outline" type="button" onClick={() => setAdding(false)}>
                {t("Annuler")}
              </button>
            )}
          </div>
        </form>
      </div>
    );
  }

  if (editing) {
    return (
      <div className="gate">
        <form className="gate-form profile-sheet" onSubmit={save}>
          <div className="profile-sheet-head">
            <Avatar profile={editing} size={56} />
            <h1>
              {editing.name}
              {!!editing.maxAge && <span className="kid-tag">{t("Enfant")}</span>}
            </h1>
          </div>
          <span className="lab">{t("Nom")}</span>
          <input autoFocus value={name} onChange={(e) => setName(e.target.value)} maxLength={30} aria-label={t("Nom")} />
          <span className="lab">{t("Langue de l'interface")}</span>
          <LangPicker value={lang} onChange={setLangChoice} />
          <KidsPicker value={maxAge} onChange={setMaxAge} />
          {error && <p className="error" role="alert">{error}</p>}
          <div className="gate-actions">
            <button className="btn btn-play" type="submit" disabled={!name.trim()}>
              {t("Enregistrer")}
            </button>
            <button className="btn btn-danger-outline" type="button" onClick={() => setConfirm(true)}>
              {t("Supprimer le profil")}
            </button>
            <button className="btn btn-outline" type="button" onClick={() => setEditing(null)}>
              {t("Annuler")}
            </button>
          </div>
        </form>
        {confirm && (
          <div ref={confirmBox} className="confirm" role="alertdialog" aria-modal="true" aria-label={t("Confirmer la suppression")}>
            <p>{t("Supprimer le profil {name} ? Sa liste et son historique seront perdus.", { name: editing.name })}</p>
            <div className="gate-actions">
              <button className="btn btn-danger" onClick={() => remove(editing)}>
                {t("Supprimer")}
              </button>
              <button className="btn btn-outline" onClick={() => setConfirm(false)}>
                {t("Annuler")}
              </button>
            </div>
          </div>
        )}
      </div>
    );
  }

  return (
    <div className="gate">
      <h1>{manage ? t("Gérer les profils") : t("Qui regarde ?")}</h1>
      <ul className="gate-list" data-nav-row>
        {profiles?.map((p, i) => (
          <li key={p.id}>
            <button
              className="gate-profile"
              data-nav-item
              autoFocus={i === 0}
              onClick={() => (manage ? open(p) : setProfile(p))}
              aria-label={manage ? t("Modifier {name}", { name: p.name }) : p.name}
            >
              <Avatar profile={p} size={140} />
              {manage && (
                <span className="gate-delete">
                  <Icon name="edit" size={44} />
                </span>
              )}
              <span className="gate-name">
                {p.name}
                {!!p.maxAge && <span className="kid-tag">{t("Enfant")}</span>}
              </span>
            </button>
          </li>
        ))}
        {!manage && (
          <li>
            <button
              className="gate-profile"
              data-nav-item
              onClick={() => {
                setName("");
                setLangChoice(deviceLang());
                setMaxAge(0);
                setAdding(true);
              }}
            >
              <span className="avatar avatar-add" style={{ width: 140, height: 140 }}>
                <Icon name="plus" size={64} />
              </span>
              <span className="gate-name">{t("Ajouter")}</span>
            </button>
          </li>
        )}
      </ul>
      {error && <p className="error" role="alert">{error}</p>}
      {profiles && profiles.length > 0 && (
        <button className="btn btn-outline" onClick={() => setManage((m) => !m)}>
          {manage ? t("Terminé") : t("Gérer les profils")}
        </button>
      )}
    </div>
  );
}
