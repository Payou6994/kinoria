import { useEffect, useState } from "react";
import type { Row as RowData } from "../api";
import { Icon } from "../icons";
import { Card } from "./Card";

function perPage(w: number) {
  if (w >= 1500) return 6;
  if (w >= 1100) return 5;
  if (w >= 800) return 4;
  if (w >= 500) return 3;
  return 2;
}

function usePerPage() {
  const [n, setN] = useState(() => perPage(window.innerWidth));
  useEffect(() => {
    const on = () => setN(perPage(window.innerWidth));
    window.addEventListener("resize", on);
    return () => window.removeEventListener("resize", on);
  }, []);
  return n;
}

export function Row({ row }: { row: RowData }) {
  const n = usePerPage();
  const pages = Math.ceil(row.items.length / n);
  const [page, setPage] = useState(0);
  const [moved, setMoved] = useState(false);

  useEffect(() => setPage((p) => Math.min(p, pages - 1)), [pages]);

  const go = (d: number) => {
    setMoved(true);
    setPage((p) => (p + d + pages) % pages);
  };

  return (
    <section className="row" style={{ ["--per-page" as string]: n }}>
      <div className="row-head">
        <h2>{row.title}</h2>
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
          <button className="row-arrow left" aria-label="Précédent" onClick={() => go(-1)}>
            <Icon name="left" size={36} />
          </button>
        )}
        <div className="row-track" style={{ transform: `translateX(${-page * 100}%)` }}>
          {row.items.map((t) => (
            <div className="row-item" key={t.id}>
              <Card title={t} />
            </div>
          ))}
        </div>
        {pages > 1 && (
          <button className="row-arrow right" aria-label="Suivant" onClick={() => go(1)}>
            <Icon name="right" size={36} />
          </button>
        )}
      </div>
    </section>
  );
}
