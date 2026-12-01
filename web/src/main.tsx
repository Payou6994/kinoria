import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "@fontsource-variable/archivo/standard.css";
import "@fontsource-variable/source-serif-4";
import App from "./App";
import { tvApp } from "./device";
import "./styles.css";
import "./theme.css";

// Mode TV : allège le rendu (voir « Mode TV » dans theme.css).
if (tvApp) document.documentElement.classList.add("tv");

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
