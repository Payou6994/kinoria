import { currentLang, t } from "../i18n";
import { Icon } from "../icons";
import { subtitleLabel, trackLabel, type Track } from "../tracks";

/** Playback speeds of the panel (mockup « Lecteur Kinoria »). */
const SPEEDS = [0.75, 1, 1.25, 1.5, 2];

/** Audio, subtitles and speed panel of the web player (mockup « Lecteur Kinoria »; ticket #161: taken out of Player). */
export function PlayerPanel(props: {
  audioTracks: Track[];
  audio: number;
  onAudio: (index: number) => void;
  textSubs: Track[];
  imageSubs: Track[];
  sub: number;
  onSub: (index: number) => void;
  rate: number;
  onRate: (rate: number) => void;
  onClose: () => void;
}) {
  const { audioTracks, audio, onAudio, textSubs, imageSubs, sub, onSub, rate, onRate, onClose } = props;
  return (
    <div className="player-panel" role="dialog" aria-label={t("Audio et sous-titres")} onClick={(e) => e.stopPropagation()}>
      <button className="player-panel-close" data-nav-item onClick={onClose} aria-label={t("Fermer")}>
        <Icon name="close" size={22} />
      </button>
      <div className="player-panel-cols" data-nav-row>
        <div className="player-panel-col" role="menu" aria-label={t("Audio")}>
          <p className="player-panel-title">{t("Audio")}</p>
          {audioTracks.map((tr) => (
            <button
              key={tr.index}
              role="menuitemradio"
              aria-checked={tr.index === audio}
              data-nav-item
              className={`player-panel-item${tr.index === audio ? " active" : ""}`}
              onClick={() => onAudio(tr.index)}
            >
              <PanelLabel label={trackLabel(tr)} />
            </button>
          ))}
        </div>
        <div className="player-panel-col" role="menu" aria-label={t("Sous-titres")}>
          <p className="player-panel-title">{t("Sous-titres")}</p>
          {[-1, ...textSubs.map((tk) => tk.index)].map((i) => (
            <button
              key={i}
              role="menuitemradio"
              aria-checked={i === sub}
              data-nav-item
              className={`player-panel-item${i === sub ? " active" : ""}`}
              onClick={() => onSub(i)}
            >
              <PanelLabel label={i < 0 ? t("Désactivés") : subtitleLabel(textSubs.find((tk) => tk.index === i)!)} />
            </button>
          ))}
          {imageSubs.map((tk) => (
            <p key={tk.index} className="player-panel-item is-unavailable" aria-disabled="true">
              <PanelLabel label={`${subtitleLabel(tk)} · ${t("image · applications seulement")}`} />
            </p>
          ))}
          {imageSubs.length > 0 && (
            <p className="player-panel-note">
              {t("Le navigateur n'affiche pas ces sous-titres (images). Ils s'affichent dans les applications Kinoria TV et iPhone.")}
            </p>
          )}
        </div>
      </div>
      <div className="player-panel-speed" role="radiogroup" aria-label={t("Vitesse")}>
        <p className="player-panel-title">{t("Vitesse")}</p>
        <div className="player-speed" data-nav-row>
          {SPEEDS.map((r) => (
            <button
              key={r}
              role="radio"
              aria-checked={r === rate}
              data-nav-item
              className={r === rate ? "active" : ""}
              onClick={() => onRate(r)}
            >
              {new Intl.NumberFormat(currentLang()).format(r)}×
            </button>
          ))}
        </div>
      </div>
    </div>
  );
}

/** Panel entry: the language in large type, the rest (format, forced…) below it, as in the mockup. */
function PanelLabel({ label }: { label: string }) {
  const [head, ...rest] = label.split(" · ");
  return (
    <>
      <span>{head}</span>
      {rest.length > 0 && <small>{rest.join(" · ")}</small>}
    </>
  );
}
