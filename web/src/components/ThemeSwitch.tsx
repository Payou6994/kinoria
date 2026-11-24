import { useEffect, useState } from "react";

const THEMES = [
  ["base", "Actuel"],
  ["cine", "Ciné-club"],
  ["neon", "Néon"],
  ["affiche", "Affiche"],
] as const;

const FONTS = [
  ["fraunces", "Fraunces"],
  ["dmserif", "DM Serif"],
  ["bricolage", "Bricolage"],
  ["outfit", "Outfit"],
  ["jakarta", "Jakarta"],
] as const;

type Theme = (typeof THEMES)[number][0];
type Font = (typeof FONTS)[number][0];

function stored<T extends string>(key: string, allowed: readonly (readonly [T, string])[], fallback: T): T {
  try {
    const v = localStorage.getItem(key);
    if (allowed.some(([k]) => k === v)) return v as T;
  } catch {
    /* stockage indisponible */
  }
  return fallback;
}

function save(key: string, v: string) {
  try {
    localStorage.setItem(key, v);
  } catch {
    /* stockage indisponible */
  }
}

/** Sélecteur temporaire pour comparer les directions visuelles et les polices de titre. */
export function ThemeSwitch() {
  const [theme, setTheme] = useState<Theme>(() => stored("bingarr.theme", THEMES, "base"));
  const [font, setFont] = useState<Font>(() => stored("bingarr.font", FONTS, "fraunces"));

  useEffect(() => {
    const d = document.documentElement.dataset;
    if (theme === "base") delete d.theme;
    else d.theme = theme;
    if (font === "fraunces") delete d.font;
    else d.font = font;
    save("bingarr.theme", theme);
    save("bingarr.font", font);
  }, [theme, font]);

  return (
    <div className="theme-switch">
      <div className="theme-row" role="radiogroup" aria-label="Thème">
        <small>Style</small>
        {THEMES.map(([k, label]) => (
          <button key={k} className={k === theme ? "on" : ""} role="radio" aria-checked={k === theme} onClick={() => setTheme(k)}>
            {label}
          </button>
        ))}
      </div>
      {theme === "cine" && (
        <div className="theme-row" role="radiogroup" aria-label="Police des titres">
          <small>Titres</small>
          {FONTS.map(([k, label]) => (
            <button key={k} className={k === font ? "on" : ""} role="radio" aria-checked={k === font} onClick={() => setFont(k)}>
              {label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
