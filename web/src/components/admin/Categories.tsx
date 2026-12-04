import { useEffect, useState } from "react";
import { admin, type Categories, type Category } from "../../api";
import { errorText, t, tn } from "../../i18n";
import { num } from "./format";

export function categoryGroup(name: string): string {
  const m = name.match(/^\s*[|│┃｜]?\s*([A-Z]{2,4}(?:-[A-Z]{2,4})?)\s*[|│┃｜]/);
  return m ? m[1] : t("Autres");
}

type CatState = { kind: "idle" } | { kind: "loading" } | { kind: "error"; message: string } | ({ kind: "ready" } & Categories);

/**
 * Selection of the provider categories to import, grouped by language or country; all imported by default.
 * `load` reads the categories (by default those of the saved source); without `showCounts`, no title counts
 * (first-run wizard: nothing is synced yet).
 */
export function CategoriesPanel({
  excluded,
  setExcluded,
  load: loadCategories = admin.categories,
  showCounts = true,
  title = t("Catégories importées"),
  intro,
}: {
  excluded: string[];
  setExcluded: (v: string[]) => void;
  load?: () => Promise<Categories>;
  showCounts?: boolean;
  title?: string;
  intro?: string;
}) {
  const [state, setState] = useState<CatState>({ kind: "idle" });
  const [tab, setTab] = useState<"movies" | "series" | "live">("movies");
  const [filter, setFilter] = useState("");
  const [open, setOpen] = useState<string[]>([]);

  const load = () => {
    setState({ kind: "loading" });
    loadCategories()
      .then((c) => setState({ kind: "ready", movies: c.movies, series: c.series, live: c.live ?? [] }))
      .catch((e) => setState({ kind: "error", message: errorText(e) }));
  };
  useEffect(load, []);

  const isOut = (n: string) => excluded.includes(n);
  const setOut = (names: string[], out: boolean) =>
    setExcluded(out ? [...new Set([...excluded, ...names])] : excluded.filter((n) => !names.includes(n)));

  if (state.kind !== "ready") {
    return (
      <div className="panel">
        <h3>{title}</h3>
        {state.kind === "error" ? (
          <>
            <p className="error" role="alert">{state.message}</p>
            <button type="button" className="btn btn-more" onClick={load}>
              {t("Réessayer")}
            </button>
          </>
        ) : (
          <p className="muted">{t("Chargement des catégories du fournisseur…")}</p>
        )}
      </div>
    );
  }

  const cats = state[tab];
  const f = filter.trim().toLowerCase();
  const groups = new Map<string, Category[]>();
  for (const c of cats) {
    if (f && !c.name.toLowerCase().includes(f)) continue;
    const g = categoryGroup(c.name);
    groups.set(g, [...(groups.get(g) ?? []), c]);
  }
  // Largest groups first (imported titles), then by name.
  const ordered = [...groups.entries()].sort(
    ([a, ca], [b, cb]) => cb.reduce((s, c) => s + c.count, 0) - ca.reduce((s, c) => s + c.count, 0) || a.localeCompare(b),
  );
  const outCount = cats.filter((c) => isOut(c.name)).length;

  return (
    <div className="panel">
      <h3>{title}</h3>
      {intro && <p className="muted">{intro}</p>}
      {showCounts && !intro && (
        <p className="muted">
          {t(
            "Décochez ce que vous ne voulez pas (langues, contenus adultes…), puis enregistrez : la synchronisation suivante applique le tri. Le nombre de titres est celui de la dernière synchronisation ; un titre présent dans plusieurs catégories compte dans chacune.",
          )}
        </p>
      )}
      <div className="cat-toolbar">
        <div className="season-tabs" role="tablist" aria-label={t("Type")}>
          {(
            [
              ["movies", t("Films ({n})", { n: state.movies.length })],
              ["series", t("Séries ({n})", { n: state.series.length })],
              ["live", t("TV en direct ({n})", { n: state.live.length })],
            ] as const
          ).map(([v, l]) => (
            <button key={v} type="button" role="tab" aria-selected={tab === v} className={`season-tab${tab === v ? " active" : ""}`} onClick={() => setTab(v)}>
              {l}
            </button>
          ))}
        </div>
        <input className="cat-filter" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={t("Rechercher une catégorie")} />
      </div>
      <p className="cat-summary">
        {tn(outCount, "{n} catégorie exclue sur {total}", "{n} catégories exclues sur {total}", { total: cats.length })}
        {outCount > 0 && <span className="muted"> · {t("« Garder seulement » ne touche que l'onglet affiché")}</span>}
      </p>
      <div className="cat-groups">
        {ordered.map(([g, list]) => {
          const names = list.map((c) => c.name);
          const kept = list.filter((c) => !isOut(c.name)).length;
          const titles = list.reduce((s, c) => s + c.count, 0);
          const expanded = open.includes(g) || !!f;
          return (
            <div key={g} className="cat-group">
              <div className="cat-group-head">
                <input
                  type="checkbox"
                  aria-label={t("Importer le groupe {g}", { g })}
                  checked={kept === list.length}
                  ref={(el) => {
                    if (el) el.indeterminate = kept > 0 && kept < list.length
                  }}
                  onChange={(e) => setOut(names, !e.target.checked)}
                />
                <button type="button" className="cat-group-name" onClick={() => setOpen(expanded ? open.filter((x) => x !== g) : [...open, g])} aria-expanded={expanded}>
                  <strong>{g}</strong>
                  <span className="muted">
                    {t("{kept} / {total} catégories", { kept, total: list.length })}
                    {showCounts && " · "}
                    {showCounts && (tab === "live" ? tn(titles, "{n} chaîne", "{n} chaînes") : tn(titles, "{n} titre", "{n} titres"))}
                  </span>
                </button>
                <button
                  type="button"
                  className="cat-only"
                  title={t("Exclure tous les autres groupes que {g}", { g })}
                  onClick={() => setExcluded([...new Set([...excluded.filter((n) => !names.includes(n)), ...cats.map((c) => c.name).filter((n) => !names.includes(n))])])}
                >
                  {t("Garder seulement")}
                </button>
              </div>
              {expanded && (
                <div className="cat-list">
                  {list.map((c) => (
                    <label key={c.name} className={`cat-item${isOut(c.name) ? " out" : ""}`}>
                      <input type="checkbox" checked={!isOut(c.name)} onChange={(e) => setOut([c.name], !e.target.checked)} />
                      <span>{c.name}</span>
                      <span className="muted">{isOut(c.name) ? t("exclue") : showCounts ? num(c.count) : ""}</span>
                    </label>
                  ))}
                </div>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}

/** Summary of an account's restrictions (empty if it has none). */
