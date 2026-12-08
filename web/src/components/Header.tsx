import { useEffect, useRef, useState } from "react";
import { api, type User } from "../api";
import { changeServer } from "../device";
import { Icon, type IconName } from "../icons";
import { setProfile, useProfile } from "../profile";
import { navigate, useLocation } from "../router";
import { signOut } from "../session";
import { Avatar } from "./Profiles";
import { errorText, t } from "../i18n";
import { useBackClose } from "../useBackClose";
import { useFocusTrap } from "../useFocusTrap";

/** Top bar links, labelled in the current language (called at render time). */
const links = () =>
  [
    ["/", t("Accueil")],
    ["/series", t("Séries")],
    ["/films", t("Films")],
    ["/direct", t("En direct")],
    ["/nouveautes", t("Nouveautés")],
    ["/ma-liste", t("Ma liste")],
  ] as const;

/** Bottom tabs on phones (the top bar has no room for all the links). */
const tabs = (): [string, string, IconName][] => [
  ["/", t("Accueil"), "home"],
  ["/series", t("Séries"), "series"],
  ["/films", t("Films"), "film"],
  ["/direct", t("Direct"), "tv"],
  ["/ma-liste", t("Ma liste"), "list"],
];

/** Links allowed for the account (permissions: no movies, series or live TV). */
function allowed(user: User, to: string) {
  const r = user.isAdmin ? undefined : user.rights;
  return !((to === "/films" && r?.noMovies) || (to === "/series" && r?.noSeries) || (to === "/direct" && r?.noLive));
}

export function Header({ user }: { user: User }) {
  const { path, params } = useLocation();
  const [solid, setSolid] = useState(false);
  const [open, setOpen] = useState(path === "/recherche");
  const input = useRef<HTMLInputElement>(null);
  const back = useRef("/");
  const q = path === "/recherche" ? (params.get("q") ?? "") : "";

  useEffect(() => {
    const onScroll = () => setSolid(window.scrollY > 10);
    onScroll();
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => window.removeEventListener("scroll", onScroll);
  }, []);

  // Leaving the search page folds the field back into the magnifier, unless it is being typed in (ticket #241: on the
  // TV it lost focus while still filled, so its blur never closed it).
  useEffect(() => {
    if (path === "/recherche") return setOpen(true);
    back.current = path + location.search;
    if (document.activeElement !== input.current) setOpen(false);
  }, [path]);

  const onSearch = (v: string) => {
    if (v.trim() === "") {
      navigate(back.current, { replace: true });
      return;
    }
    const to = `/recherche?q=${encodeURIComponent(v)}`;
    navigate(to, { replace: path === "/recherche", keepScroll: path === "/recherche" });
  };

  // Back (remote) or Escape closes the empty search field instead of leaving the page (seen on the TV, ticket #159).
  useBackClose(open && q === "", () => {
    setOpen(false);
    input.current?.blur();
  });

  return (
    // The whole bar forms one remote-navigation row: links, magnifier, search field, account.
    <header className={`topbar${solid ? " solid" : ""}`} data-nav-row>
      <a className="brand" href="/" /* i18n-ignore: product name */ onClick={(e) => (e.preventDefault(), navigate("/"))}>
        KINORIA
      </a>
      <nav className="nav">
        {links()
          .filter(([to]) => allowed(user, to))
          .map(([to, label]) => (
          <a
            key={to}
            href={to}
            className={path === to ? "active" : ""}
            data-nav-item
            onClick={(e) => (e.preventDefault(), navigate(to))}
          >
            {label}
          </a>
        ))}
      </nav>
      <div className="tools">
        <div className={`searchbox${open ? " open" : ""}`}>
          <button
            className="icon-btn"
            data-nav-item
            aria-label={t("Rechercher")}
            onClick={() => {
              setOpen(true);
              setTimeout(() => input.current?.focus(), 0);
            }}
          >
            <Icon name="search" size={22} />
          </button>
          <input
            ref={input}
            data-nav-item
            type="search"
            placeholder={t("Titres, genres…")}
            aria-label={t("Rechercher")}
            value={q}
            onChange={(e) => onSearch(e.target.value)}
            onBlur={() => q === "" && setOpen(false)}
          />
        </div>
        <AccountMenu user={user} />
      </div>
      <nav className="tabbar" aria-label={t("Navigation principale")}>
        {tabs()
          .filter(([to]) => allowed(user, to))
          .map(([to, label, icon]) => (
            <a key={to} href={to} className={path === to ? "active" : ""} onClick={(e) => (e.preventDefault(), navigate(to))}>
              <Icon name={icon} size={22} />
              <span>{label}</span>
            </a>
          ))}
      </nav>
    </header>
  );
}

/** Account menu: opens on click, closes on outside click, with Escape or when changing page. */
function AccountMenu({ user }: { user: User }) {
  const profile = useProfile();
  const { path } = useLocation();
  const [open, setOpen] = useState(false);
  const [exiting, setExiting] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => setOpen(false), [path]);

  useEffect(() => {
    if (!open) return;
    const outside = (e: MouseEvent) => !ref.current?.contains(e.target as Node) && setOpen(false);
    document.addEventListener("mousedown", outside);
    return () => document.removeEventListener("mousedown", outside);
  }, [open]);
  useBackClose(open, () => setOpen(false));

  const switchServer = changeServer();
  // Kids profile (ticket #22): switching profile asks for the account password; no account, no administration.
  const kids = !!profile?.maxAge;
  const items: [string, () => void][] = kids
    ? [
        [t("Changer de profil"), () => setExiting(true)],
        [t("À propos"), () => navigate("/a-propos")],
      ]
    : [
        [t("Changer de profil"), () => setProfile(null)],
        [t("Mon compte"), () => navigate("/compte")],
        ...(user.isAdmin ? ([[t("Administration"), () => navigate("/admin")]] as [string, () => void][]) : []),
        ...(switchServer ? ([[t("Changer de serveur"), switchServer]] as [string, () => void][]) : []),
        [t("À propos"), () => navigate("/a-propos")],
        [t("Se déconnecter"), () => void signOut()],
      ];

  return (
    <div className="profile-menu" ref={ref}>
      <button className="profile-btn" data-nav-item onClick={() => setOpen((o) => !o)} aria-expanded={open} aria-haspopup="menu" aria-label={t("Menu du compte")}>
        {profile ? (
          <Avatar profile={profile} />
        ) : (
          <span className="avatar avatar-empty">
            <Icon name="user" size={18} />
          </span>
        )}
        <Icon name="down" size={14} />
      </button>
      {open && (
        <div className="profile-dropdown" role="menu">
          <p className="muted">
            {profile ? `${profile.name} · ` : ""}
            {user.username}
          </p>
          {items.map(([label, act]) => (
            <button
              key={label}
              role="menuitem"
              data-nav-item
              onClick={() => {
                setOpen(false);
                act();
              }}
            >
              {label}
            </button>
          ))}
        </div>
      )}
      {exiting && <KidsExit onDone={() => setExiting(false)} />}
    </div>
  );
}

/** Leaving a kids profile: account password (mock-up, "Profile and language"). */
function KidsExit({ onDone }: { onDone: () => void }) {
  useBackClose(true, onDone);
  const box = useRef<HTMLDivElement>(null);
  useFocusTrap(box);
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string>();
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(undefined);
    try {
      // The server leaves the kids profile only with the password (ticket #154).
      await api.selectProfile(0, password);
      onDone();
      void setProfile(null, { sync: false });
    } catch (err) {
      setError(errorText(err));
    }
  };
  return (
    <div ref={box} className="confirm" role="dialog" aria-modal="true" aria-label={t("Quitter le profil enfant")}>
      <form className="gate-form" onSubmit={submit}>
        <span className="lab">{t("Quitter le profil enfant")}</span>
        <input type="password" autoFocus autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} aria-label={t("Mot de passe")} />
        <p className="muted">{t("Mot de passe du compte, pour passer à un autre profil.")}</p>
        {error && <p className="error" role="alert">{error}</p>}
        <div className="gate-actions">
          <button className="btn btn-play" type="submit" disabled={!password}>
            {t("Continuer")}
          </button>
          <button className="btn btn-outline" type="button" onClick={onDone}>
            {t("Annuler")}
          </button>
        </div>
      </form>
    </div>
  );
}
