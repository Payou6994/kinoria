import { episodeCode, type Episode } from "../api";
import { t } from "../i18n";
import { Icon } from "../icons";
import { sliderMove } from "../playerrules";
import { fmt } from "./playerInfo";

/** Bottom of the player: progress bar and buttons. It only shows and asks: the player itself moves and plays. */
export function PlayerControls({
  current,
  total,
  playing,
  muted,
  menu,
  audioLabel,
  next,
  onSeek,
  onStep,
  onToggle,
  onMute,
  onMenu,
  onNext,
  onFullscreen,
}: {
  /** Position and duration, in seconds (total 0: unknown). */
  current: number;
  total: number;
  playing: boolean;
  muted: boolean;
  /** Audio and subtitles panel open. */
  menu: boolean;
  /** Language and format of the audio being played. */
  audioLabel: string;
  next?: Episode | null;
  onSeek: (to: number) => void;
  onStep: (delta: number) => void;
  onToggle: () => void;
  onMute: () => void;
  onMenu: () => void;
  onNext: () => void;
  onFullscreen: () => void;
}) {
  const pct = total ? Math.min(100, (current / total) * 100) : 0;
  return (
    <div className="player-bottom">
      <div
        className="player-progress"
        role="slider"
        tabIndex={0}
        aria-label={t("Position")}
        aria-valuemin={0}
        aria-valuemax={Math.round(total)}
        aria-valuenow={Math.round(current)}
        aria-valuetext={t("{current} sur {total}", { current: fmt(current), total: fmt(total) })}
        onKeyDown={(e) => {
          const move = sliderMove(e.key, total);
          if (!move) return;
          e.preventDefault();
          e.stopPropagation();
          if ("by" in move) onStep(move.by);
          else onSeek(move.to);
        }}
        onClick={(e) => {
          if (!total) return;
          const r = e.currentTarget.getBoundingClientRect();
          onSeek(((e.clientX - r.left) / r.width) * total);
        }}
      >
        <div className="player-progress-fill" style={{ width: `${pct}%` }} />
        <div className="player-progress-knob" style={{ left: `${pct}%` }} />
      </div>
      <div className="player-controls" data-nav-row>
        <button className="player-btn" data-nav-item onClick={() => onStep(-10)} aria-label={t("Reculer de 10 secondes")}>
          <Icon name="back10" size={30} />
        </button>
        <button className="player-btn player-btn-main" data-nav-item onClick={onToggle} aria-label={playing ? t("Pause") : t("Lecture")}>
          <Icon name={playing ? "pause" : "play"} size={30} />
        </button>
        <button className="player-btn" data-nav-item onClick={() => onStep(10)} aria-label={t("Avancer de 10 secondes")}>
          <Icon name="fwd10" size={30} />
        </button>
        <span className="player-time">
          {fmt(current)} <span className="player-time-total">/ {total ? fmt(total) : "--:--"}</span>
        </span>
        <button className="player-btn push" data-nav-item onClick={onMute} aria-label={muted ? t("Activer le son") : t("Couper le son")}>
          <Icon name={muted ? "mute" : "sound"} size={28} />
        </button>
        <button
          className="player-chip"
          data-nav-item
          onClick={onMenu}
          aria-label={t("Audio et sous-titres")}
          aria-expanded={menu}
          title={t("Audio et sous-titres")}
        >
          <Icon name="audio" size={22} />
          <span>{audioLabel}</span>
        </button>
        {next && (
          <button
            className="player-chip"
            data-nav-item
            onClick={onNext}
            aria-label={t("Épisode suivant")}
            title={t("Épisode suivant : {code}", { code: episodeCode(next) })}
          >
            <Icon name="next" size={20} />
            <span>{t("Épisode suivant")}</span>
          </button>
        )}
        <button className="player-btn" data-nav-item onClick={onFullscreen} aria-label={t("Plein écran")}>
          <Icon name="fullscreen" size={28} />
        </button>
      </div>
    </div>
  );
}
