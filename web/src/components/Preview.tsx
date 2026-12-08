import { useLayoutEffect, useState } from "react";
import { genresOf, type Title } from "../api";
import { Icon } from "../icons";
import { useMyList } from "../mylist";
import { navigate } from "../router";
import { CardArt } from "./Card";
import { titlePath } from "../paths";
import { tvApp } from "../device";
import { useProfile } from "../profile";
import { playTitle } from "../progress";
import { Trailer } from "./Trailer";
import { formatRating, t } from "../i18n";

export interface PreviewState {
  title: Title;
  rect: DOMRect;
}

const SCALE = 1.5;

/** Tile enlarged on hover, positioned above the original card. */
export function Preview({ state, onClose }: { state: PreviewState; onClose: () => void }) {
  const profile = useProfile();
  const { title, rect } = state;
  const list = useMyList();
  const [shown, setShown] = useState(false);

  const width = rect.width * SCALE;
  const margin = window.innerWidth * 0.04;
  let left = rect.left + rect.width / 2 - width / 2;
  let origin = "center";
  if (left < margin) {
    left = rect.left;
    origin = "left";
  } else if (left + width > window.innerWidth - margin) { // i18n-ignore: comparison, not text
    left = rect.right - width;
    origin = "right";
  }
  const top = rect.top + window.scrollY - (rect.height * SCALE - rect.height) / 2;

  useLayoutEffect(() => {
    const id = requestAnimationFrame(() => setShown(true));
    return () => cancelAnimationFrame(id);
  }, []);

  const open = () => {
    onClose();
    navigate(titlePath(title.id));
  };

  return (
    <div
      className={`preview${shown ? " shown" : ""}`}
      style={{ left, top, width, transformOrigin: `${origin} top` }}
      onMouseLeave={onClose}
    >
      <button className="preview-media" onClick={open} aria-label={title.name}>
        <CardArt title={title} sizes="(max-width: 600px) 90vw, 30vw" />
        {title.trailer && !tvApp && <Trailer id={title.trailer} delay={1000} maxMs={60_000} />}
      </button>
      <div className="preview-body">
        <div className="preview-actions">
          <button className="round white" onClick={() => (onClose(), void playTitle(title, profile?.id))} title={t("Lecture")} aria-label={t("Lecture")}>
            <Icon name="play" size={20} />
          </button>
          <button
            className="round"
            onClick={() => list.toggle(title.id)}
            aria-label={list.has(title.id) ? t("Retirer de ma liste") : t("Ajouter à ma liste")}
            title={list.has(title.id) ? t("Retirer de ma liste") : t("Ajouter à ma liste")}
          >
            <Icon name={list.has(title.id) ? "check" : "plus"} size={18} />
          </button>
          <button className="round push" onClick={open} aria-label={t("Plus d'infos")} title={t("Plus d'infos")}>
            <Icon name="down" size={18} />
          </button>
        </div>
        <p className="preview-meta">
          {title.new && <span className="new-badge">{t("Nouveau")}</span>}
          {title.rating ? <span className="score">★ {formatRating(title.rating)}</span> : null}
          {title.year ? <span>{title.year}</span> : null}
          <span className="badge">{title.kind === "series" ? t("Série") : t("Film")}</span>
        </p>
        <p className="preview-genres">{genresOf(title)
          .slice(0, 3)
          .map((g) => t(g))
          .join(" • ")}</p>
      </div>
    </div>
  );
}
