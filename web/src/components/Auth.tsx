import { useEffect, useState } from "react";
import { auth } from "../api";
import { signedIn } from "../session";

function Shell({ title, subtitle, children }: { title: string; subtitle?: string; children: React.ReactNode }) {
  return (
    <div className="auth">
      <div className="auth-card">
        <span className="brand auth-brand">kinoria</span>
        <h1>{title}</h1>
        {subtitle && <p className="muted">{subtitle}</p>}
        {children}
      </div>
    </div>
  );
}

function Field(props: { label: string; type?: string; value: string; onChange: (v: string) => void; autoFocus?: boolean; autoComplete?: string }) {
  return (
    <label className="field">
      <span>{props.label}</span>
      <input
        type={props.type ?? "text"}
        value={props.value}
        onChange={(e) => props.onChange(e.target.value)}
        autoFocus={props.autoFocus}
        autoComplete={props.autoComplete}
        required
      />
    </label>
  );
}

export function SetupPage() {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(undefined);
    if (password !== confirm) {
      setError("Les deux mots de passe ne correspondent pas.");
      return;
    }
    setBusy(true);
    try {
      signedIn(await auth.setup(username, password));
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Shell title="Bienvenue sur Kinoria" subtitle="Créez le compte administrateur du serveur. Vous configurerez ensuite la source (compte Xtream) et TMDb.">
      <form className="auth-form" onSubmit={submit}>
        <Field label="Identifiant" value={username} onChange={setUsername} autoFocus autoComplete="username" />
        <Field label="Mot de passe (8 caractères minimum)" type="password" value={password} onChange={setPassword} autoComplete="new-password" />
        <Field label="Confirmer le mot de passe" type="password" value={confirm} onChange={setConfirm} autoComplete="new-password" />
        {error && <p className="error" role="alert">{error}</p>}
        <button className="btn btn-play btn-block" type="submit" disabled={busy}>
          Créer le compte administrateur
        </button>
      </form>
    </Shell>
  );
}

/** Page d'un lien d'invitation : la personne invitée choisit son identifiant et son mot de passe. */
export function InvitePage({ token }: { token: string }) {
  const [state, setState] = useState<"checking" | "valid" | "invalid">("checking");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    auth
      .inviteStatus(token)
      .then(() => setState("valid"))
      .catch(() => setState("invalid"));
  }, [token]);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(undefined);
    if (password !== confirm) {
      setError("Les deux mots de passe ne correspondent pas.");
      return;
    }
    setBusy(true);
    try {
      const u = await auth.redeemInvite(token, username, password);
      history.replaceState(null, "", "/"); // le lien ne sert plus
      signedIn(u);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  if (state === "checking") return <div className="auth" />;
  if (state === "invalid") {
    return (
      <Shell title="Invitation" subtitle="Ce lien d'invitation n'est plus valable : il a déjà servi ou a expiré. Demandez-en un nouveau.">
        <a className="btn btn-more btn-block" href="/">
          Se connecter
        </a>
      </Shell>
    );
  }
  return (
    <Shell title="Bienvenue sur Kinoria" subtitle="Vous êtes invité : choisissez votre identifiant et votre mot de passe.">
      <form className="auth-form" onSubmit={submit}>
        <Field label="Identifiant" value={username} onChange={setUsername} autoFocus autoComplete="username" />
        <Field label="Mot de passe (8 caractères minimum)" type="password" value={password} onChange={setPassword} autoComplete="new-password" />
        <Field label="Confirmer le mot de passe" type="password" value={confirm} onChange={setConfirm} autoComplete="new-password" />
        {error && <p className="error" role="alert">{error}</p>}
        <button className="btn btn-play btn-block" type="submit" disabled={busy}>
          Créer mon compte
        </button>
      </form>
    </Shell>
  );
}

export function LoginPage() {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(undefined);
    setBusy(true);
    try {
      signedIn(await auth.login(username, password));
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Shell title="Connexion">
      <form className="auth-form" onSubmit={submit}>
        <Field label="Identifiant" value={username} onChange={setUsername} autoFocus autoComplete="username" />
        <Field label="Mot de passe" type="password" value={password} onChange={setPassword} autoComplete="current-password" />
        {error && <p className="error" role="alert">{error}</p>}
        <button className="btn btn-play btn-block" type="submit" disabled={busy}>
          Se connecter
        </button>
      </form>
    </Shell>
  );
}

export function AccountPage({ username }: { username: string }) {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [msg, setMsg] = useState<{ ok: boolean; text: string }>();

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setMsg(undefined);
    try {
      await auth.changePassword(current, next);
      setCurrent("");
      setNext("");
      setMsg({ ok: true, text: "Mot de passe modifié. Les autres appareils ont été déconnectés." });
    } catch (err) {
      setMsg({ ok: false, text: err instanceof Error ? err.message : String(err) });
    }
  };

  return (
    <section className="page narrow">
      <h1 className="page-title">Mon compte</h1>
      <p className="muted">Connecté en tant que {username}.</p>
      <form className="panel auth-form" onSubmit={submit}>
        <h2>Changer de mot de passe</h2>
        <Field label="Mot de passe actuel" type="password" value={current} onChange={setCurrent} autoComplete="current-password" />
        <Field label="Nouveau mot de passe (8 caractères minimum)" type="password" value={next} onChange={setNext} autoComplete="new-password" />
        {msg && <p className={msg.ok ? "success" : "error"}>{msg.text}</p>}
        <button className="btn btn-play" type="submit">
          Enregistrer
        </button>
      </form>
    </section>
  );
}

export { Field };
