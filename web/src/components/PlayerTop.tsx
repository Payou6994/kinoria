import { episodeCode } from "../api";
import { t } from "../i18n";
import { Icon } from "../icons";
import { formatInfo, type PlayInfo } from "./playerInfo";

/**
 * Top bar of the player: back, title and episode, how the browser gets the version played, and its quality pills
 * (mockup « Lecteur Kinoria »).
 */
export function PlayerTop({ info, pills, soundOut, onExit }: { info: PlayInfo | null; pills: string[]; soundOut: string; onExit: () => void }) {
  const format = info && formatInfo(info, soundOut);
  return (
    <div className="player-top">
      <button className="player-btn" onClick={onExit} aria-label={t("Retour")}>
        <Icon name="left" size={30} />
      </button>
      {info?.title && (
        <div className="player-titles">
          <span className="player-title">{info.title.name}</span>
          {info.episode && (
            <span className="player-episode">
              {episodeCode(info.episode)}
              {info.episode.name ? ` · ${info.episode.name}` : ""}
            </span>
          )}
          {format && (
            <span className="player-format" title={format.title}>
              {info.container.toUpperCase()} · {format.text}
            </span>
          )}
        </div>
      )}
      {pills.length > 0 && (
        <div className="player-pills">
          {pills.map((q) => (
            <span key={q} className={`badge-q${/vision|^dv$/i.test(q) ? " q-dv" : /hdr|hlg/i.test(q) ? " q-hdr" : ""}`}>
              {q}
            </span>
          ))}
        </div>
      )}
    </div>
  );
}
