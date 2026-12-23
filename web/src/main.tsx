import "./i18n"; // first: interface language and Accept-Language header of /api calls
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "@fontsource-variable/archivo/standard.css";
import "@fontsource-variable/source-serif-4";
import App from "./App";
import { ErrorBoundary } from "./components/ErrorBoundary";
import { tvApp } from "./device";
import { useLang } from "./i18n";
import { mayReload } from "./stale";
import "./theme.css";

// TV mode: lightens rendering (see "TV mode" in theme.css).
if (tvApp) document.documentElement.classList.add("tv");

window.addEventListener("vite:preloadError", (e) => {
  if (!mayReload(sessionStorage, Date.now())) return;
  e.preventDefault();
  location.reload();
});

/** Language change (profile choice or settings): the whole interface is redrawn in the new language. */
function Root() {
  const lang = useLang();
  return <App key={lang} />;
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ErrorBoundary>
      <Root />
    </ErrorBoundary>
  </StrictMode>,
);
