import { useCallback, useEffect, useRef, useState } from "react";
import { genresOf, heroSize, img, type Title } from "../api";
import { Icon } from "../icons";
import { navigate } from "../router";
import { titlePath } from "../paths";
import { tvApp } from "../device";
import { useProfile } from "../profile";
import { playTitle } from "../progress";
import { QualityChips } from "./TechInfo";
import { Trailer } from "./Trailer";
import { formatRating, t } from "../i18n";

export function TitleArt({ title, className }: { title: Title; className: string }) {
  const [broken, setBroken] = useState(false);
  if (title.logo && !broken) {
    return <img className={`${className} title-logo`} src={img(title.logo, "w500")} alt={title.name} onError={() => setBroken(true)} />;
  }
  return <h1 className={className}>{title.name}</h1>;
}

/** Phone-width screen (the layout's narrow breakpoint), followed as the window changes. */
function useNarrow() {
  const query = "(max-width: 799px)";
  const [narrow, setNarrow] = useState(() => matchMedia(query).matches);
  useEffect(() => {
    const m = matchMedia(query);
    const on = () => setNarrow(m.matches);
    m.addEventListener("change", on);
    return () => m.removeEventListener("change", on);
  }, []);
  return narrow;
}

/** Background trailer: stopped when the banner leaves the screen, with a sound button. */
export function useHeroTrailer(title: Title) {
  const ref = useRef<HTMLElement>(null);
  const [inView, setInView] = useState(true);
  const [ended, setEnded] = useState(false);
  const [muted, setMuted] = useState(true);
  const onEnd = useCallback(() => setEnded(true), []);

  useEffect(() => {
    setEnded(false);
  }, [title.id]);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const io = new IntersectionObserver(([e]) => setInView(e.intersectionRatio > 0.4), { threshold: [0, 0.4, 1] });
    io.observe(el);
    return () => io.disconnect();
  }, []);

  // Phones: the still image only, the trailer would run behind the synopsis and its sound button over the text
  // (ticket #248).
  const narrow = useNarrow();
  const playing = !tvApp && !narrow && !!title.trailer && inView && !ended;
  const trailer = playing ? <Trailer id={title.trailer!} delay={3500} muted={muted} onEnd={onEnd} /> : null;
  const soundButton = playing ? (
    <button className="round sound" onClick={() => setMuted((m) => !m)} aria-label={muted ? t("Activer le son") : t("Couper le son")}>
      <Icon name={muted ? "mute" : "sound"} size={18} />
    </button>
  ) : null;
  return { ref, trailer, soundButton };
}

export function Hero({ title }: { title: Title }) {
  const profile = useProfile();
  const { ref, trailer, soundButton } = useHeroTrailer(title);
  const genres = genresOf(title).slice(0, 3);
  return (
    <section className="hero" ref={ref} data-nav-row>
      <img className="hero-img fade" src={img(title.backdrop || title.poster, heroSize())} alt="" onLoad={(e) => e.currentTarget.classList.add("loaded")} />
      {trailer}
      <div className="hero-vignette" />
      <div className="hero-info">
        <TitleArt title={title} className="hero-title" />
        <p className="hero-meta">
          {title.new && <span className="new-badge">{t("Nouveau")}</span>}
          {title.kind === "series" ? t("Série") : t("Film")}
          {title.year ? ` · ${title.year}` : ""}
          {genres.length > 0 && ` · ${genres.map((g) => t(g)).join(" · ")}`}
          {title.rating ? ` · ★ ${formatRating(title.rating)}` : ""}
        </p>
        <QualityChips quality={title.quality} />
        <p className="hero-synopsis">{title.description}</p>
        <div className="hero-actions">
          <button className="btn btn-play" title={t("Lecture")} onClick={() => void playTitle(title, profile?.id)} data-nav-item>
            <Icon name="play" size={24} /> {t("Lecture")}
          </button>
          <button className="btn btn-more" onClick={() => navigate(titlePath(title.id))} data-nav-item>
            <Icon name="info" size={24} /> {t("Plus d'infos")}
          </button>
        </div>
      </div>
      <div className="hero-side">{soundButton}</div>
    </section>
  );
}
