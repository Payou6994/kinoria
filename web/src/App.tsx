import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { Title } from "./api";
import { PreviewContext, type PreviewApi } from "./components/Card";
import { Details } from "./components/Details";
import { Header } from "./components/Header";
import { Preview, type PreviewState } from "./components/Preview";
import { Browse, MyListPage, SearchPage } from "./pages";
import { useLocation } from "./router";

export default function App() {
  const { path, params } = useLocation();
  const [preview, setPreview] = useState<PreviewState | null>(null);
  const shownAt = useRef(0);
  const detailsId = Number(params.get("t")) || 0;
  const genre = params.get("genre") ?? undefined;

  const previewApi = useMemo<PreviewApi>(
    () => ({
      show: (title: Title, el: HTMLElement) => {
        shownAt.current = Date.now();
        setPreview({ title, rect: el.getBoundingClientRect() });
      },
      cancel: () => {},
    }),
    [],
  );
  const closePreview = useCallback(() => setPreview(null), []);

  useEffect(() => {
    setPreview(null);
  }, [path, detailsId]);

  useEffect(() => {
    if (!preview) return;
    const close = () => Date.now() - shownAt.current > 100 && setPreview(null);
    window.addEventListener("scroll", close, { passive: true });
    return () => window.removeEventListener("scroll", close);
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
    default:
      page = <Browse query={{}} />;
  }

  return (
    <PreviewContext.Provider value={previewApi}>
      <Header />
      <main>{page}</main>
      {preview && <Preview key={preview.title.id} state={preview} onClose={closePreview} />}
      {detailsId > 0 && <Details id={detailsId} />}
    </PreviewContext.Provider>
  );
}
