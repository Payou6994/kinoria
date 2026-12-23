import { useEffect, useState } from "react";
import { auth } from "../api";
import { errorText, t } from "../i18n";
import { signedIn } from "../session";
import { AppPasswords } from "./AppPasswords";
import { TestPatterns } from "./TestPatterns";

function Shell({ title, subtitle, children }: { title: string; subtitle?: string; children: React.ReactNode }) {
  return (
    <div className="auth">
      <div className="auth-card">
        <span className="brand auth-brand">kinoria{/* i18n-ignore: brand */}</span>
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
      setError(t("Les deux mots de passe ne correspondent pas."));
      return;
    }
    setBusy(true);
    try {
      signedIn(await auth.setup(username, password));
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Shell
      title={t("Bienvenue sur Kinoria")}
      subtitle={t("Créez le compte administrateur du serveur. Vous configurerez ensuite la source (compte Xtream) et TMDb.")}
    >
      <form className="auth-form" onSubmit={submit}>
        <Field label={t("Identifiant")} value={username} onChange={setUsername} autoFocus autoComplete="username" />
        <Field label={t("Mot de passe (8 caractères minimum)")} type="password" value={password} onChange={setPassword} autoComplete="new-password" />
        <Field label={t("Confirmer le mot de passe")} type="password" value={confirm} onChange={setConfirm} autoComplete="new-password" />
        {error && <p className="error" role="alert">{error}</p>}
        <button className="btn btn-play btn-block" type="submit" disabled={busy}>
          {t("Créer le compte administrateur")}
        </button>
      </form>
    </Shell>
  );
}

/** Invitation link page: the invited person chooses their username and password. */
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
      setError(t("Les deux mots de passe ne correspondent pas."));
      return;
    }
    setBusy(true);
    try {
      const u = await auth.redeemInvite(token, username, password);
      history.replaceState(null, "", "/"); // the link is no longer valid
      signedIn(u);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  if (state === "checking") return <div className="auth" />;
  if (state === "invalid") {
    return (
      <Shell
        title={t("Invitation")}
        subtitle={t("Ce lien d'invitation n'est plus valable : il a déjà servi ou a expiré. Demandez-en un nouveau.")}
      >
        <a className="btn btn-more btn-block" href="/">
          {t("Se connecter")}
        </a>
      </Shell>
    );
  }
  return (
    <Shell title={t("Bienvenue sur Kinoria")} subtitle={t("Vous êtes invité : choisissez votre identifiant et votre mot de passe.")}>
      <form className="auth-form" onSubmit={submit}>
        <Field label={t("Identifiant")} value={username} onChange={setUsername} autoFocus autoComplete="username" />
        <Field label={t("Mot de passe (8 caractères minimum)")} type="password" value={password} onChange={setPassword} autoComplete="new-password" />
        <Field label={t("Confirmer le mot de passe")} type="password" value={confirm} onChange={setConfirm} autoComplete="new-password" />
        {error && <p className="error" role="alert">{error}</p>}
        <button className="btn btn-play btn-block" type="submit" disabled={busy}>
          {t("Créer mon compte")}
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
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Shell title={t("Connexion")}>
      <form className="auth-form" onSubmit={submit}>
        <Field label={t("Identifiant")} value={username} onChange={setUsername} autoFocus autoComplete="username" />
        <Field label={t("Mot de passe")} type="password" value={password} onChange={setPassword} autoComplete="current-password" />
        {error && <p className="error" role="alert">{error}</p>}
        <button className="btn btn-play btn-block" type="submit" disabled={busy}>
          {t("Se connecter")}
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
      setMsg({ ok: true, text: t("Mot de passe modifié. Les autres appareils ont été déconnectés et les mots de passe d'application retirés.") });
    } catch (err) {
      setMsg({ ok: false, text: errorText(err) });
    }
  };

  return (
    <section className="page narrow">
      <h1 className="page-title">{t("Mon compte")}</h1>
      <p className="muted">{t("Connecté en tant que {username}.", { username })}</p>
      <form className="panel auth-form" onSubmit={submit}>
        <h2>{t("Changer de mot de passe")}</h2>
        <Field label={t("Mot de passe actuel")} type="password" value={current} onChange={setCurrent} autoComplete="current-password" />
        <Field label={t("Nouveau mot de passe (8 caractères minimum)")} type="password" value={next} onChange={setNext} autoComplete="new-password" />
        {msg && <p className={msg.ok ? "success" : "error"}>{msg.text}</p>}
        <button className="btn btn-play" type="submit">
          {t("Enregistrer")}
        </button>
      </form>
      <AppPasswords username={username} />
      <TestPatterns />
    </section>
  );
}

export { Field };
