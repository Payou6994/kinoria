import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, type Title } from "./api";
import { PreviewContext, type PreviewApi } from "./components/Card";
import { TitlePage } from "./components/Details";
import { Header } from "./components/Header";
import { Preview, type PreviewState } from "./components/Preview";
import { ProfileGate } from "./components/Profiles";
import { ThemeSwitch } from "./components/ThemeSwitch";
import { installKeyboardNav } from "./nav";
import { Browse, MyListPage, PersonPage, SearchPage } from "./pages";
import { setProfile, useProfile } from "./profile";
import { useLocation } from "./router";

export default function App() {
  const profile = useProfile();

  // Un profil supprimé ailleurs ne doit pas rester sélectionné.
  useEffect(() => {
    if (!profile) return;
    api
      .profiles()
      .then((ps) => {
        if (!ps.some((p) => p.id === profile.id)) setProfile(null);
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

  return (
    <>
      {profile ? <Shell /> : <ProfileGate />}
      <ThemeSwitch />
    </>
  );
}

function Shell() {
  const { path, params } = useLocation();
  const [preview, setPreview] = useState<PreviewState | null>(null);
  const shownAt = useRef(0);
  const genre = params.get("genre") ?? undefined;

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
      page = <Browse query={{ kind: "movie", genre }} heading={{ label: "Films", kind: "movie", base: "/films" }} />;
      break;
    case "/series":
      page = <Browse query={{ kind: "series", genre }} heading={{ label: "Séries", kind: "series", base: "/series" }} />;
      break;
    case "/nouveautes":
      page = <Browse query={{ view: "new" }} />;
      break;
    case "/ma-liste":
      page = <MyListPage />;
      break;
    case "/recherche":
      page = <SearchPage q={params.get("q") ?? ""} />;
      break;
    case "/personne": {
      const name = params.get("nom") ?? "";
      page = name ? <PersonPage name={name} /> : <Browse query={{}} />;
      break;
    }
    default: {
      const m = path.match(/^\/titre\/(\d+)$/);
      page = m ? <TitlePage id={Number(m[1])} /> : <Browse query={{}} />;
    }
  }

  return (
    <PreviewContext.Provider value={previewApi}>
      <Header />
      <main>{page}</main>
      {preview && <Preview key={preview.title.id} state={preview} onClose={closePreview} />}
    </PreviewContext.Provider>
  );
}
