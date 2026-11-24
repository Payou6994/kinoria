import { useEffect, useRef, useState } from "react";
import type { User } from "../api";
import { Icon } from "../icons";
import { setProfile, useProfile } from "../profile";
import { navigate, useLocation } from "../router";
import { signOut } from "../session";
import { Avatar } from "./Profiles";

const links = [
  ["/", "Accueil"],
  ["/series", "Séries"],
  ["/films", "Films"],
  ["/nouveautes", "Nouveautés"],
  ["/ma-liste", "Ma liste"],
] as const;

export function Header({ user }: { user: User }) {
  const { path, params } = useLocation();
  const profile = useProfile();
  const [menu, setMenu] = useState(false);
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

  useEffect(() => {
    if (path !== "/recherche") back.current = path + location.search;
  }, [path]);

  const onSearch = (v: string) => {
    if (v.trim() === "") {
      navigate(back.current, { replace: true });
      return;
    }
    const to = `/recherche?q=${encodeURIComponent(v)}`;
    navigate(to, { replace: path === "/recherche", keepScroll: path === "/recherche" });
  };

  return (
    <header className={`topbar${solid ? " solid" : ""}`}>
      <a className="brand" href="/" onClick={(e) => (e.preventDefault(), navigate("/"))}>
        BINGARR
      </a>
      <nav className="nav" data-nav-row>
        {links.map(([to, label]) => (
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
            aria-label="Rechercher"
            onClick={() => {
              setOpen(true);
              setTimeout(() => input.current?.focus(), 0);
            }}
          >
            <Icon name="search" size={22} />
          </button>
          <input
            ref={input}
            type="search"
            placeholder="Titres, genres…"
            value={q}
            onChange={(e) => onSearch(e.target.value)}
            onBlur={() => q === "" && setOpen(false)}
          />
        </div>
        <div className="profile-menu" onMouseLeave={() => setMenu(false)}>
          <button className="profile-btn" onClick={() => setMenu((m) => !m)} aria-expanded={menu} aria-label="Menu du compte">
            {profile ? <Avatar profile={profile} /> : <span className="avatar avatar-empty"><Icon name="user" size={18} /></span>}
            <Icon name="down" size={14} />
          </button>
          {menu && (
            <div className="profile-dropdown">
              <p className="muted">
                {profile ? `${profile.name} · ` : ""}
                {user.username}
              </p>
              {[
                ["Changer de profil", () => setProfile(null)],
                ["Mon compte", () => navigate("/compte")],
                ...(user.isAdmin ? [["Administration", () => navigate("/admin")] as const] : []),
                ["Se déconnecter", () => void signOut()],
              ].map(([label, act]) => (
                <button
                  key={label as string}
                  onClick={() => {
                    setMenu(false);
                    (act as () => void)();
                  }}
                >
                  {label as string}
                </button>
              ))}
            </div>
          )}
        </div>
      </div>
    </header>
  );
}
