import { createContext, useContext, useRef, useState } from "react";
import { episodeCode, img, type ResumeItem, type Title } from "../api";
import { Icon } from "../icons";
import { navigate } from "../router";
import { playPath, titlePath } from "../paths";
import { watched } from "../progress";
import { useWatched } from "../watched";
import { t } from "../i18n";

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
      {title.new && <span className="card-new">{t("Nouveau")}</span>}
      <CardQuality quality={title.quality} />
    </>
  );
}

/** Qualité la plus haute d'un titre, en haut à gauche de la vignette : « 4K · DV · ATMOS ». Sobre (pas de couleur par format,
 * réservée à la fiche et au lecteur) ; le HDR n'est pas répété quand le Dolby Vision est là. */
function CardQuality({ quality }: { quality?: string[] }) {
  if (!quality?.length) return null;
  const has = new Set(quality);
  const parts = [has.has("4k") && "4K", has.has("dv") ? "DV" : has.has("hdr") && "HDR", has.has("atmos") && "Atmos"].filter(Boolean);
  if (!parts.length) return null;
  return (
    <span className="card-quality" aria-label={t("Qualité : {list}", { list: parts.join(", ") })}>
      {parts.join(" · ")}
    </span>
  );
}

export function Card({ title, variant = "landscape" }: { title: Title; variant?: "landscape" | "grid" }) {
  const preview = useContext(PreviewContext);
  const seen = useWatched().has(title.id);
  const timer = useRef<number>(undefined);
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
      aria-label={seen ? t("{name} (vu)", { name: title.name }) : title.name}
    >
      <CardArt title={title} />
      {seen && (
        <span className="card-seen" title={t("Vu")}>
          <Icon name="check" size={14} /> {t("Vu")}
        </span>
      )}
    </button>
  );
}

/** Vignette de « Reprendre » : un clic relance la lecture là où elle s'est arrêtée ; la croix retire le titre de la rangée. */
export function ResumeCard({ item, onForget }: { item: ResumeItem; onForget: () => void }) {
  const { title, episode } = item;
  const seen = watched(item);
  const label = t("Reprendre {name}", { name: `${title.name}${episode ? ` ${episodeCode(episode)}` : ""}` });
  return (
    <div className="resume-card">
      <button className="card card-landscape" data-nav-item onClick={() => navigate(playPath(title.id, episode?.id))} aria-label={label} title={label}>
        <CardArt title={title} />
        <span className="resume-play" aria-hidden="true">
          <Icon name="play" size={28} />
        </span>
        {seen > 0 && (
          <span className="progress-bar card-bar">
            <span style={{ width: `${seen * 100}%` }} />
          </span>
        )}
      </button>
      {episode && (
        <span className="resume-episode">
          {episodeCode(episode)}
          {episode.name ? ` · ${episode.name}` : ""}
        </span>
      )}
      <button className="resume-forget" onClick={onForget} aria-label={t("Retirer {name} de « Reprendre »", { name: title.name })} title={t("Retirer de la rangée")}>
        <Icon name="close" size={16} />
      </button>
    </div>
  );
}
