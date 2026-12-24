import { createContext, useContext, useRef, useState } from "react";
import { episodeCode, img, type NewEpisodeItem, type ResumeItem, type Title } from "../api";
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

/** Width of a tile on screen (six to two per row, see .grid in theme.css), for the browser's choice of image size. */
const TILE_SIZES = "(max-width: 600px) 48vw, (max-width: 1099px) 25vw, 17vw";

/**
 * Tile visual: backdrop (or poster), logo or title, "New" badge. The backdrop comes in two sizes: small
 * tiles and 1x screens take the 300 px image instead of the 780 px one. sizes: width of the visual on screen.
 */
export function CardArt({ title, sizes = TILE_SIZES }: { title: Title; sizes?: string }) {
  const [broken, setBroken] = useState(false);
  const [logoBroken, setLogoBroken] = useState(false);
  const src = img(title.backdrop, "w780") ?? img(title.poster, "w500");
  const srcSet = title.backdrop ? `${img(title.backdrop, "w300")} 300w, ${src} 780w` : undefined;
  return (
    <>
      {src && !broken ? (
        <img
          src={src}
          srcSet={srcSet}
          sizes={srcSet ? sizes : undefined}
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

/** Highest quality of a title, top left of the tile: "4K · DV · ATMOS". Understated (no colour per format,
 * reserved for the details page and the player); HDR is not repeated when Dolby Vision is present. */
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

/**
 * order: number in a saga, shown on the tile; current: the film whose page shows the row (ivory frame).
 */
export function Card({
  title,
  variant = "landscape",
  order,
  current,
}: {
  title: Title;
  variant?: "landscape" | "grid";
  order?: number;
  current?: boolean;
}) {
  const preview = useContext(PreviewContext);
  const seen = useWatched().has(title.id);
  const timer = useRef<number>(undefined);
  const ref = useRef<HTMLButtonElement>(null);

  return (
    <button
      ref={ref}
      className={`card card-${variant}${current ? " card-current" : ""}`}
      data-nav-item
      data-nav-key={title.id}
      onClick={() => navigate(titlePath(title.id))}
      onMouseEnter={() => {
        if (!matchMedia("(hover: hover)").matches) return;
        timer.current = window.setTimeout(() => ref.current && preview.show(title, ref.current), HOVER_DELAY);
      }}
      onMouseLeave={() => clearTimeout(timer.current)}
      aria-label={seen ? t("{name} (vu)", { name: title.name }) : title.name}
    >
      <CardArt title={title} />
      {order !== undefined && (
        <span className="card-order" aria-hidden="true">
          {order}
        </span>
      )}
      {seen && (
        <span className="card-seen" title={t("Vu")}>
          <Icon name="check" size={14} /> {t("Vu")}
        </span>
      )}
    </button>
  );
}

/** "Continue watching" tile: a click resumes playback where it stopped; the cross removes the title from the row. */
export function ResumeCard({ item, onForget }: { item: ResumeItem; onForget: () => void }) {
  const { title, episode } = item;
  const seen = watched(item);
  const label = t("Reprendre {name}", { name: `${title.name}${episode ? ` ${episodeCode(episode)}` : ""}` });
  return (
    <div className="resume-card">
      <button className="card card-landscape" data-nav-item data-nav-key={title.id} onClick={() => navigate(playPath(title.id, episode?.id))} aria-label={label} title={label}>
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

/** "New episodes" tile (ticket #289): a click plays the first new episode; the badge says how many are new. */
export function NewEpisodeCard({ item }: { item: NewEpisodeItem }) {
  const { title, episode, count } = item;
  const code = `${title.name} ${episodeCode(episode)}`;
  const label = t("Regarder {name}", { name: code });
  return (
    <div className="resume-card">
      <button className="card card-landscape" data-nav-item data-nav-key={title.id} onClick={() => navigate(playPath(title.id, episode.id))} aria-label={label} title={label}>
        <CardArt title={{ ...title, new: false }} />
        <span className="card-new">{count > 1 ? t("{n} nouveaux", { n: count }) : t("Nouveau")}</span>
        <span className="resume-play" aria-hidden="true">
          <Icon name="play" size={28} />
        </span>
      </button>
      <span className="resume-episode">
        {episodeCode(episode)}
        {episode.name ? ` · ${episode.name}` : ""}
      </span>
    </div>
  );
}
