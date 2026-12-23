import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { admin, api, type Title, type User } from "./api";
import { AccountPage, InvitePage, LoginPage, SetupPage } from "./components/Auth";
import { PreviewContext, type PreviewApi } from "./components/Card";
import AppUpdate from "./components/AppUpdate";
import { TitlePage } from "./components/Details";
import { SagaPage } from "./components/Saga";
import { LoadError } from "./components/EmptyState";
import { Header } from "./components/Header";
import { LivePage } from "./components/Live";
import { Preview, type PreviewState } from "./components/Preview";
import { ProfileGate } from "./components/Profiles";
import { installKeyboardNav } from "./nav";
import { AboutPage, Browse, CatalogPage, MyListPage, PersonPage, SearchPage } from "./pages";
import { setProfile, useProfile } from "./profile";
import { livePagePath } from "./paths";
import { navigate, useLocation } from "./router";
import { refreshSession, useSession } from "./session";
import { t } from "./i18n";
import { androidApp, tvApp } from "./device";

// Heavy pages, loaded on demand: administration, the first-run wizard and the players don't
// weigh on the home page (lighter initial script, especially for the TV).
const AdminPage = lazy(() => import("./components/Admin").then((m) => ({ default: m.AdminPage })));
const SetupWizard = lazy(() => import("./components/Setup").then((m) => ({ default: m.SetupWizard })));
const Player = lazy(() => import("./components/Player").then((m) => ({ default: m.Player })));
const LivePlayer = lazy(() => import("./components/LivePlayer").then((m) => ({ default: m.LivePlayer })));

export default function App() {
  const session = useSession();
  // Remote and keyboard navigation from the very first screen: sign-in, invitation and first run included (they
  // were only reachable with a mouse before).
  useEffect(
    () =>
      installKeyboardNav(() => {
        if (location.pathname !== "/") history.back();
      }),
    [],
  );
  if (session.state === "loading") return <div className="auth" />;
  if (session.state === "error")
    return (
      <div className="auth">
        <LoadError kicker="Kinoria" error={session.error} onRetry={() => void refreshSession()} />
      </div>
    );
  if (session.state === "setup") return <SetupPage />;
  if (session.state === "login") {
    // Invitation link: account creation (no session).
    const invite = location.pathname.match(/^\/invitation\/([\w-]{20,})$/);
    return invite ? <InvitePage token={invite[1]} /> : <LoginPage />;
  }
  return <SignedIn user={session.user} />;
}

function SignedIn({ user }: { user: User }) {
  const profile = useProfile();
  const { path } = useLocation();
  // First run: as long as no source is configured, the administrator goes through the wizard.
  const [needsSetup, setNeedsSetup] = useState(false);
  useEffect(() => {
    if (!user.isAdmin) return;
    admin
      .status()
      .then((s) => setNeedsSetup(!s.sourceReady))
      .catch(() => {});
  }, [user.isAdmin]);

  // The server keeps the profile of the session: at start, its choice wins over the browser's copy (a
  // kids profile cannot be left by clearing the browser's data); a profile chosen before this version is handed to it.
  const restored = useRef(false);
  useEffect(() => {
    if (restored.current) return;
    restored.current = true;
    api
      .profiles()
      .then((ps) => {
        const kept = user.profile ? ps.find((p) => p.id === user.profile) : undefined;
        if (kept) {
          if (kept.id !== profile?.id) void setProfile(kept, { sync: false });
        } else if (profile) {
          const fresh = ps.find((p) => p.id === profile.id);
          void setProfile(fresh ?? null);
        }
      })
      .catch(() => {});
  }, [user.profile, profile]);

  // A profile deleted elsewhere must not stay selected; a renamed profile (or recoloured by the style) is
  // refreshed, since the browser keeps its own copy of the choice.
  useEffect(() => {
    if (!profile) return;
    api
      .profiles()
      .then((ps) => {
        const fresh = ps.find((p) => p.id === profile.id);
        if (!fresh) void setProfile(null);
        else if (fresh.name !== profile.name || fresh.color !== profile.color) void setProfile(fresh, { sync: false });
      })
      .catch(() => {});
  }, [profile]);

  if (user.isAdmin && (path === "/bienvenue" || (needsSetup && !path.startsWith("/admin")))) {
    return (
      <Suspense fallback={<Loading />}>
        <SetupWizard onDone={() => setNeedsSetup(false)} />
      </Suspense>
    );
  }
  // Administration and account stay reachable without choosing a profile.
  if (!profile && !path.startsWith("/admin") && path !== "/compte") return <ProfileGate />;
  const live = path.match(/^\/direct\/(\d+)$/);
  if (live && profile) {
    // No key on the address: channel zapping replaces it without recreating the player.
    return (
      <Suspense fallback={<Loading />}>
      <LivePlayer
        id={Number(live[1])}
        list={new URLSearchParams(location.search).get("liste") ?? ""}
        replay={Number(new URLSearchParams(location.search).get("revoir")) || 0}
        replayFrom={Number(new URLSearchParams(location.search).get("depuis")) || 0}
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
  // Bundled test pattern (#288), opened from the account page.
  const mire = path.match(/^\/mire\/([\w-]+)$/);
  if (mire && profile) {
    return (
      <Suspense fallback={<Loading />}>
        <Player key={path} id={0} pattern={mire[1]} onExit={() => navigate("/compte", { replace: true })} />
      </Suspense>
    );
  }
  return <Shell user={user} />;
}

function Shell({ user }: { user: User }) {
  // The whole page is put in full screen by the player, so that the next episode stays in it: back to the pages, it ends.
  useEffect(() => {
    if (document.fullscreenElement) void document.exitFullscreen().catch(() => {});
  }, []);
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
      const saga = path.match(/^\/saga\/(\d+)$/);
      if (m) page = <TitlePage id={Number(m[1])} />;
      else if (saga) page = <SagaPage id={Number(saga[1])} />;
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
      {(tvApp || androidApp) && <AppUpdate />}
    </PreviewContext.Provider>
  );
}

/** Loading a heavy page (administration, player): ivory indicator in the centre. */
function Loading() {
  return <div className="player-spinner" role="status" aria-label={t("Chargement")} />;
}
