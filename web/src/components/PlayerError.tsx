import { t } from "../i18n";

/** Playback error: its message, « Réessayer » (selected at once for the remote) and back. */
export function PlayerError({ message, back = t("Retour"), onRetry, onExit }: { message: string; back?: string; onRetry: () => void; onExit: () => void }) {
  return (
    <div className="player-error" role="alert" data-nav-row>
      <p>{message}</p>
      <div className="player-error-actions">
        <button className="btn btn-play" onClick={onRetry} autoFocus data-nav-item>
          {t("Réessayer")}
        </button>
        <button className="btn btn-more" onClick={onExit} data-nav-item>
          {back}
        </button>
      </div>
    </div>
  );
}
