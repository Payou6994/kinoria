import { useEffect, useState } from "react";

const THEMES = [
  ["base", "Actuel"],
  ["cine", "Ciné-club"],
  ["neon", "Néon"],
  ["affiche", "Affiche"],
] as const;

type Theme = (typeof THEMES)[number][0];
const KEY = "bingarr.theme";

function initial(): Theme {
  try {
    const v = localStorage.getItem(KEY);
    if (THEMES.some(([k]) => k === v)) return v as Theme;
  } catch {
    /* stockage indisponible */
  }
  return "base";
}

/** Sélecteur temporaire pour comparer les directions visuelles. */
export function ThemeSwitch() {
  const [theme, setTheme] = useState<Theme>(initial);

  useEffect(() => {
    if (theme === "base") delete document.documentElement.dataset.theme;
    else document.documentElement.dataset.theme = theme;
    try {
      localStorage.setItem(KEY, theme);
    } catch {
      /* stockage indisponible */
    }
  }, [theme]);

  return (
    <div className="theme-switch" role="radiogroup" aria-label="Thème">
      {THEMES.map(([k, label]) => (
        <button key={k} className={k === theme ? "on" : ""} role="radio" aria-checked={k === theme} onClick={() => setTheme(k)}>
          {label}
        </button>
      ))}
    </div>
  );
}
