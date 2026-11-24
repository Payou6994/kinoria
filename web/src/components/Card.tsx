import { createContext, useContext, useRef, useState } from "react";
import { img, type Title } from "../api";
import { navigate } from "../router";
import { titlePath } from "./Details";

export interface PreviewApi {
  show: (t: Title, el: HTMLElement) => void;
  cancel: () => void;
}

export const PreviewContext = createContext<PreviewApi>({ show: () => {}, cancel: () => {} });

const HOVER_DELAY = 450;

export function Card({ title, variant = "landscape" }: { title: Title; variant?: "landscape" | "grid" }) {
  const preview = useContext(PreviewContext);
  const timer = useRef<number>();
  const ref = useRef<HTMLButtonElement>(null);
  const [broken, setBroken] = useState(false);
  const src = img(title.backdrop, "w780") ?? img(title.poster, "w500");
  const isPoster = !title.backdrop;

  return (
    <button
      ref={ref}
      className={`card card-${variant}`}
      onClick={() => navigate(titlePath(title.id))}
      onMouseEnter={() => {
        if (!matchMedia("(hover: hover)").matches) return;
        timer.current = window.setTimeout(() => ref.current && preview.show(title, ref.current), HOVER_DELAY);
      }}
      onMouseLeave={() => {
        clearTimeout(timer.current);
        preview.cancel();
      }}
      aria-label={title.name}
    >
      {src && !broken ? (
        <img
          src={src}
          alt=""
          loading="lazy"
          className={isPoster ? "is-poster" : ""}
          onError={() => setBroken(true)}
        />
      ) : null}
      <span className="card-title">{title.name}</span>
    </button>
  );
}
