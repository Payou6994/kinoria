import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "@fontsource-variable/inter";
import "@fontsource-variable/fraunces";
import "@fontsource-variable/fraunces/wght-italic.css";
import "@fontsource-variable/space-grotesk";
import "@fontsource/bebas-neue";
import "@fontsource-variable/bricolage-grotesque";
import "@fontsource-variable/outfit";
import "@fontsource/dm-serif-display";
import "@fontsource-variable/plus-jakarta-sans";
import App from "./App";
import "./styles.css";
import "./themes.css";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
