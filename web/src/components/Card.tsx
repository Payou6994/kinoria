import { createContext, useContext, useRef, useState } from "react";
import { img, type Title } from "../api";
import { navigate } from "../router";
import { titlePath } from "../paths";

export interface PreviewApi {
  show: (t: Title, el: HTMLElement) => void;
}

export const PreviewContext = createContext<PreviewApi>({ show: () => {} });

const HOVER_DELAY = 450;

/** Visuel d'une vignette : fond d'écran (ou affiche), logo ou titre, badge « Nouveau ». */
export function CardArt({ title }: { title: Title }) {
  const [broken, setBroken] = useState(false);
  const [logoBroken, setLogoBroken] = useState(false);
  const src = img(title.backdrop, "w780") ?? img(title.poster, "w500");
  return (
    <>
      {src && !broken ? (
        <img
          src={src}
          alt=""
          loading="lazy"
          className={`fade${title.backdrop ? "" : " is-poster"}`}
          onLoad={(e) => e.currentTarget.classList.add("loaded")}
          onError={() => setBroken(true)}
        />
      ) : null}
      {title.logo && !logoBroken ? (
        <span className="card-logo-wrap">
          <img className="card-logo" src={img(title.logo, "w300")} alt="" loading="lazy" onError={() => setLogoBroken(true)} />
        </span>
      ) : (
        <span className="card-title">{title.name}</span>
      )}
      {title.new && <span className="card-new">Nouveau</span>}
    </>
  );
}

export function Card({ title, variant = "landscape" }: { title: Title; variant?: "landscape" | "grid" }) {
  const preview = useContext(PreviewContext);
  const timer = useRef<number>();
  const ref = useRef<HTMLButtonElement>(null);

  return (
    <button
      ref={ref}
      className={`card card-${variant}`}
      data-nav-item
      onClick={() => navigate(titlePath(title.id))}
      onMouseEnter={() => {
        if (!matchMedia("(hover: hover)").matches) return;
        timer.current = window.setTimeout(() => ref.current && preview.show(title, ref.current), HOVER_DELAY);
      }}
      onMouseLeave={() => clearTimeout(timer.current)}
      aria-label={title.name}
    >
      <CardArt title={title} />
    </button>
  );
}
