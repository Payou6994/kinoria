import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { admin, api, type Title, type User } from "./api";
import { AccountPage, InvitePage, LoginPage, SetupPage } from "./components/Auth";
import { PreviewContext, type PreviewApi } from "./components/Card";
import { TitlePage } from "./components/Details";
import { Header } from "./components/Header";
import { LivePage } from "./components/Live";
import { Preview, type PreviewState } from "./components/Preview";
import { ProfileGate } from "./components/Profiles";
import { installKeyboardNav } from "./nav";
import { AboutPage, Browse, CatalogPage, MyListPage, PersonPage, SearchPage } from "./pages";
import { setProfile, useProfile } from "./profile";
import { livePagePath } from "./paths";
import { navigate, useLocation } from "./router";
import { useSession } from "./session";
import { t } from "./i18n";

// Pages lourdes, chargées à la demande : l'administration, l'assistant de premier démarrage et les lecteurs ne
// pèsent pas sur l'accueil (script initial plus léger, surtout pour la TV).
const AdminPage = lazy(() => import("./components/Admin").then((m) => ({ default: m.AdminPage })));
const SetupWizard = lazy(() => import("./components/Setup").then((m) => ({ default: m.SetupWizard })));
const Player = lazy(() => import("./components/Player").then((m) => ({ default: m.Player })));
const LivePlayer = lazy(() => import("./components/LivePlayer").then((m) => ({ default: m.LivePlayer })));

export default function App() {
  const session = useSession();
  if (session.state === "loading") return <div className="auth" />;
  if (session.state === "error") return <p className="error pad">{t("Serveur injoignable : {message}", { message: session.message })}</p>;
  if (session.state === "setup") return <SetupPage />;
  if (session.state === "login") {
    // Lien d'invitation : création du compte (sans session).
    const invite = location.pathname.match(/^\/invitation\/([\w-]{20,})$/);
    return invite ? <InvitePage token={invite[1]} /> : <LoginPage />;
  }
  return <SignedIn user={session.user} />;
}

function SignedIn({ user }: { user: User }) {
  const profile = useProfile();
  const { path } = useLocation();
  // Premier démarrage : tant qu'aucune source n'est configurée, l'administrateur passe par l'assistant.
  const [needsSetup, setNeedsSetup] = useState(false);
  useEffect(() => {
    if (!user.isAdmin) return;
    admin
      .status()
      .then((s) => setNeedsSetup(!s.sourceReady))
      .catch(() => {});
  }, [user.isAdmin]);

  // Un profil supprimé ailleurs ne doit pas rester sélectionné ; un profil renommé (ou recoloré par le style) est
  // remis à jour, le navigateur gardant sa copie du choix.
  useEffect(() => {
    if (!profile) return;
    api
      .profiles()
      .then((ps) => {
        const fresh = ps.find((p) => p.id === profile.id);
        if (!fresh) setProfile(null);
        else if (fresh.name !== profile.name || fresh.color !== profile.color) setProfile(fresh);
      })
      .catch(() => {});
  }, [profile]);

  useEffect(
    () =>
      installKeyboardNav(() => {
        if (location.pathname !== "/") history.back();
      }),
    [],
  );

  if (user.isAdmin && (path === "/bienvenue" || (needsSetup && !path.startsWith("/admin")))) {
    return (
      <Suspense fallback={<Loading />}>
        <SetupWizard onDone={() => setNeedsSetup(false)} />
      </Suspense>
    );
  }
  // Administration et compte restent accessibles sans choisir de profil.
  if (!profile && !path.startsWith("/admin") && path !== "/compte") return <ProfileGate />;
  const live = path.match(/^\/direct\/(\d+)$/);
  if (live && profile) {
    // Pas de clé sur l'adresse : le zapping la remplace sans recréer le lecteur.
    return (
      <Suspense fallback={<Loading />}>
      <LivePlayer
        id={Number(live[1])}
        list={new URLSearchParams(location.search).get("liste") ?? ""}
        onExit={() =>
          history.length > 1 ? history.back() : navigate(livePagePath(new URLSearchParams(location.search).get("liste") ?? ""), { replace: true })
        }
      />
      </Suspense>
    );
  }
  const play = path.match(/^\/lecture\/(\d+)(?:\/episode\/(\d+))?$/);
  if (play && profile) {
    return (
      <Suspense fallback={<Loading />}>
      <Player
        key={path}
        id={Number(play[1])}
        episode={play[2] ? Number(play[2]) : undefined}
        onExit={() => (history.length > 1 ? history.back() : navigate("/"))}
      />
      </Suspense>
    );
  }
  return <Shell user={user} />;
}

function Shell({ user }: { user: User }) {
  const { path, params } = useLocation();
  const [preview, setPreview] = useState<PreviewState | null>(null);
  const shownAt = useRef(0);
  const genre = params.get("genre") ?? undefined;
  const filters = {
    genre,
    lang: params.get("langue") ?? undefined,
    decade: params.get("periode") ?? undefined,
    quality: params.get("qualite") ?? undefined,
    sort: params.get("tri") ?? undefined,
  };

  const previewApi = useMemo<PreviewApi>(
    () => ({
      show: (title: Title, el: HTMLElement) => {
        shownAt.current = Date.now();
        setPreview({ title, rect: el.getBoundingClientRect() });
      },
    }),
    [],
  );
  const closePreview = useCallback(() => setPreview(null), []);

  useEffect(() => {
    setPreview(null);
  }, [path]);

  useEffect(() => {
    if (!preview) return;
    const close = () => Date.now() - shownAt.current > 100 && setPreview(null);
    window.addEventListener("scroll", close, { passive: true });
    window.addEventListener("keydown", close);
    return () => {
      window.removeEventListener("scroll", close);
      window.removeEventListener("keydown", close);
    };
  }, [preview]);

  let page;
  switch (path) {
    case "/films":
      page = <CatalogPage kind="movie" label={t("Films")} base="/films" filters={filters} />;
      break;
    case "/series":
      page = <CatalogPage kind="series" label={t("Séries")} base="/series" filters={filters} />;
      break;
    case "/nouveautes":
      page = <Browse query={{ view: "new" }} />;
      break;
    case "/ma-liste":
      page = <MyListPage />;
      break;
    case "/direct":
      page = <LivePage />;
      break;
    case "/recherche":
      page = <SearchPage q={params.get("q") ?? ""} />;
      break;
    case "/compte":
      page = <AccountPage username={user.username} />;
      break;
    case "/a-propos":
      page = <AboutPage />;
      break;
    case "/personne": {
      const name = params.get("nom") ?? "";
      page = name ? <PersonPage name={name} /> : <Browse query={{}} />;
      break;
    }
    default: {
      const m = path.match(/^\/titre\/(\d+)$/);
      if (m) page = <TitlePage id={Number(m[1])} />;
      else if (path.startsWith("/admin") && user.isAdmin) page = <AdminPage path={path} me={user} />;
      else page = <Browse query={{}} />;
    }
  }

  return (
    <PreviewContext.Provider value={previewApi}>
      <Header user={user} />
      <main>
        <Suspense fallback={<Loading />}>{page}</Suspense>
      </main>
      {preview && <Preview key={preview.title.id} state={preview} onClose={closePreview} />}
    </PreviewContext.Provider>
  );
}

/** Chargement d'une page lourde (administration, lecteur) : indicateur ivoire au centre. */
function Loading() {
  return <div className="player-spinner" role="status" aria-label={t("Chargement")} />;
}
