import { useEffect, useRef, useState } from "react";
import { episodeCode, img, type Episode } from "../api";
import { t } from "../i18n";
import { Icon } from "../icons";

/** Countdown of the next episode card (mockup « Lecteur Kinoria », Série · fin). */
const NEXT_IN = 8;

/**
 * Opening and end credits of an episode, only when they are known:
 * - during the opening credits, « Passer le générique » alone, focused: OK skips them;
 * - from the end credits on, the next episode card with its countdown; « Voir le générique » or Back closes it.
 */
export function PlayerCredits({
  current,
  running,
  hidden,
  intro,
  credits,
  next,
  fallbackImage,
  onSkip,
  onNext,
}: {
  current: number;
  /** The video plays: the countdown waits otherwise (paused to read a name). */
  running: boolean;
  /** Something is over the picture (audio panel): nothing is shown, but « Voir le générique » is remembered. */
  hidden: boolean;
  intro?: { start: number; end: number };
  credits?: number;
  next?: Episode | null;
  fallbackImage?: string;
  onSkip: (to: number) => void;
  /** byViewer: « Lire » pressed (false: the countdown ran out). */
  onNext: (byViewer: boolean) => void;
}) {
  const inIntro = !!intro && intro.start <= current && current < intro.end - 1;
  const inCredits = !!next && credits !== undefined && 0 < credits && credits <= current;
  const [cardClosed, setCardClosed] = useState(false);
  const [left, setLeft] = useState(NEXT_IN);
  const skip = useRef<HTMLButtonElement>(null);
  const play = useRef<HTMLButtonElement>(null);
  const showCard = inCredits && !cardClosed && !hidden;

  // Back before the credits (a seek): the card can come again.
  useEffect(() => {
    if (!inCredits) {
      setCardClosed(false);
      setLeft(NEXT_IN);
    }
  }, [inCredits]);

  useEffect(() => {
    if (inIntro && !hidden) skip.current?.focus();
  }, [inIntro, hidden]);

  useEffect(() => {
    if (!showCard) return;
    play.current?.focus();
    const back = (e: Event) => {
      e.preventDefault();
      setCardClosed(true);
    };
    window.addEventListener("kinoria-back", back);
    return () => window.removeEventListener("kinoria-back", back);
  }, [showCard]);

  useEffect(() => {
    if (!showCard || !running) return;
    const tick = window.setInterval(() => setLeft((n) => n - 1), 1000);
    return () => window.clearInterval(tick);
  }, [showCard, running]);

  useEffect(() => {
    if (showCard && left <= 0) onNext(false);
  }, [showCard, left, onNext]);

  if (hidden) return null;
  if (inIntro && !showCard)
    return (
      <button
        ref={skip}
        className="player-skip"
        data-nav-item
        onClick={(e) => {
          e.stopPropagation();
          onSkip(intro!.end);
        }}
      >
        <Icon name="next" size={20} />
        {t("Passer le générique")}
      </button>
    );
  if (!showCard || !next) return null;
  const thumb = img(next.image || fallbackImage, "w500");
  return (
    <div className="player-next" role="dialog" aria-label={t("Épisode suivant")} onClick={(e) => e.stopPropagation()} data-nav-row>
      <div className="player-next-thumb">
        {thumb && <img src={thumb} alt="" />}
        <i style={{ width: `${((NEXT_IN - Math.max(left, 0)) / NEXT_IN) * 100}%` }} />
      </div>
      <div className="player-next-body">
        <em>{t("Épisode suivant · dans {n} s", { n: Math.max(left, 0) })}</em>
        <strong>
          {episodeCode(next)}
          {next.name ? ` · ${next.name}` : ""}
        </strong>
        <div>
          <button ref={play} className="player-next-btn pri" data-nav-item onClick={() => onNext(true)}>
            <Icon name="play" size={18} />
            {t("Lire")}
          </button>
          <button className="player-next-btn sec" data-nav-item onClick={() => setCardClosed(true)}>
            {t("Voir le générique")}
          </button>
        </div>
      </div>
    </div>
  );
}
