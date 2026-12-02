import "./i18n"; // en premier : langue de l'interface et en-tête Accept-Language des appels /api
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "@fontsource-variable/archivo/standard.css";
import "@fontsource-variable/source-serif-4";
import App from "./App";
import { tvApp } from "./device";
import { useLang } from "./i18n";
import "./theme.css";

// Mode TV : allège le rendu (voir « Mode TV » dans theme.css).
if (tvApp) document.documentElement.classList.add("tv");

/** Changement de langue (choix ou fiche d'un profil) : l'interface entière est redessinée dans la nouvelle langue. */
function Root() {
  const lang = useLang();
  return <App key={lang} />;
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <Root />
  </StrictMode>,
);
