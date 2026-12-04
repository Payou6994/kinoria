import { useCallback, useEffect, useState } from "react";
import { admin, type Invite, type Rights, type User } from "../../api";
import { errorText, locale, t, tn } from "../../i18n";
import { Field } from "../Auth";
import { around } from "./Activity";
import { CategoriesPanel } from "./Categories";
import { dateTime } from "./format";

export function rightsSummary(r?: Rights): string {
  if (!r) return "";
  const parts: string[] = [];
  const no = [r.noMovies && t("films"), r.noSeries && t("séries"), r.noLive && t("TV en direct")].filter(Boolean);
  if (no.length) parts.push(t("sans {list}", { list: no.join(", ") }));
  if (r.deniedCategories?.length) parts.push(tn(r.deniedCategories.length, "{n} catégorie interdite", "{n} catégories interdites"));
  if (r.maxStreams) parts.push(tn(r.maxStreams, "{n} lecture à la fois", "{n} lectures à la fois"));
  return parts.join(" · ");
}

/** Account permissions: allowed types, forbidden categories, simultaneous streams. */
export function RightsEditor({ user, onClose, onSaved }: { user: User; onClose: () => void; onSaved: () => void }) {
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
export function InvitesPanel({ onUsed }: { onUsed: () => void }) {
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

export function UsersPage({ me }: { me: User }) {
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
