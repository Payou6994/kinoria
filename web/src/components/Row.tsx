import { useEffect, useState } from "react";
import { img, type Row as RowData, type Title } from "../api";
import { Icon } from "../icons";
import { navigate } from "../router";
import { Card } from "./Card";
import { titlePath } from "../paths";
import { t } from "../i18n";

function perPage(w: number, top10: boolean) {
  const n = w >= 1500 ? 6 : w >= 1100 ? 5 : w >= 800 ? 4 : w >= 500 ? 3 : 2;
  return top10 ? Math.max(2, n - 1) : n;
}

function usePerPage(top10: boolean) {
  const [n, setN] = useState(() => perPage(window.innerWidth, top10));
  useEffect(() => {
    const on = () => setN(perPage(window.innerWidth, top10));
    window.addEventListener("resize", on);
    return () => window.removeEventListener("resize", on);
  }, [top10]);
  return n;
}

function TopCard({ title, rank }: { title: Title; rank: number }) {
  const [broken, setBroken] = useState(false);
  return (
    <button className="top-card" data-nav-item data-nav-key={title.id} onClick={() => navigate(titlePath(title.id))} aria-label={`${rank}. ${title.name}`}>
      <span className="top-rank" aria-hidden="true">
        {rank}
      </span>
      <span className="top-poster">
        {title.poster && !broken ? (
          <img
            className="fade"
            src={img(title.poster, "w300")}
            alt=""
            loading="lazy"
            onLoad={(e) => e.currentTarget.classList.add("loaded")}
            onError={() => setBroken(true)}
          />
        ) : (
          <span className="card-title">{title.name}</span>
        )}
      </span>
    </button>
  );
}

/** Paginated row; renderItem replaces the standard tile ("Continue watching" row). */
export function Row({
  row,
  renderItem,
  onTitle,
}: {
  row: RowData;
  renderItem?: (t: Title, i: number) => React.ReactNode;
  /** The row's title leads to a page (a saga's). */
  onTitle?: () => void;
}) {
  const top10 = row.type === "top10";
  const n = usePerPage(top10);
  const pages = Math.ceil(row.items.length / n);
  const [page, setPage] = useState(0);
  const [moved, setMoved] = useState(false);

  useEffect(() => setPage((p) => Math.min(p, Math.max(0, pages - 1))), [pages]);

  const go = (d: number) => {
    setMoved(true);
    setPage((p) => (p + d + pages) % pages);
  };

  // With the keyboard, the page follows the focused tile.
  const onFocus = (e: React.FocusEvent<HTMLDivElement>) => {
    const items = Array.from(e.currentTarget.querySelectorAll("[data-nav-item]"));
    const i = items.indexOf(e.target as Element);
    if (i < 0) return;
    const p = Math.floor(i / n);
    if (p !== page) {
      setMoved(true);
      setPage(p);
    }
  };

  return (
    <section className={`row${top10 ? " row-top10" : ""}`} style={{ ["--per-page" as string]: n }} data-nav-row data-nav-id={row.id}>
      <div className="row-head">
        <h2>
          {onTitle ? (
            <button className="row-title-link" data-nav-item onClick={onTitle}>
              {row.title}
              <Icon name="right" size={20} />
            </button>
          ) : (
            row.title
          )}
        </h2>
        {pages > 1 && (
          <ol className="row-dots" aria-hidden="true">
            {Array.from({ length: pages }, (_, i) => (
              <li key={i} className={i === page ? "on" : ""} />
            ))}
          </ol>
        )}
      </div>
      <div className="row-body">
        {moved && pages > 1 && (
          <button className="row-arrow left" aria-label={t("Précédent")} tabIndex={-1} onClick={() => go(-1)}>
            <Icon name="left" size={36} />
          </button>
        )}
        <div className="row-track" style={{ transform: `translateX(${-page * 100}%)` }} onFocus={onFocus}>
          {row.items.map((t, i) => (
            <div className="row-item" key={t.id}>
              {renderItem ? renderItem(t, i) : top10 ? <TopCard title={t} rank={i + 1} /> : <Card title={t} />}
            </div>
          ))}
        </div>
        {pages > 1 && (
          <button className="row-arrow right" aria-label={t("Suivant")} tabIndex={-1} onClick={() => go(1)}>
            <Icon name="right" size={36} />
          </button>
        )}
      </div>
    </section>
  );
}

export function RowSkeleton() {
  return (
    <section className="row skeleton-row" aria-hidden="true">
      <div className="row-head">
        <span className="skeleton-title" />
      </div>
      <div className="row-body">
        <div className="row-track">
          {Array.from({ length: 7 }, (_, i) => (
            <div className="row-item" key={i}>
              <span className="card skeleton" />
            </div>
          ))}
        </div>
      </div>
    </section>
  );
}
