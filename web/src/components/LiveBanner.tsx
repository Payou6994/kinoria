import type { RefObject } from "react";
import type { Channel, Programme } from "../api";
import { t } from "../i18n";
import { Icon } from "../icons";
import { elapsed } from "../liverules";
import { ChannelLogo, clock } from "./Channel";

/** What airs on a channel; channel: the one this guide belongs to. */
export interface ChannelGuide {
  now?: Programme;
  next?: Programme;
  channel?: number;
}

/** Banner of the live player: channel, programme and its progress, back to live or to its start, favourite. */
export function LiveBanner({ channel, guide, replayAt, pausedAt, favorite, favButton, onLive, onRestart, onFavorite }: {
  channel: Channel;
  guide: ChannelGuide;
  /** Replayed programme: time being watched (Unix seconds); undefined on the live broadcast. */
  replayAt?: number;
  /** Live TV paused: time it was paused at (Unix seconds). */
  pausedAt?: number;
  favorite: boolean;
  favButton: RefObject<HTMLButtonElement | null>;
  onLive: () => void;
  /** Undefined: the programme cannot be played from its start (channel without an archive). */
  onRestart?: () => void;
  onFavorite: () => void;
}) {
  const progStart = guide.now ? Date.parse(guide.now.start) / 1000 : 0;
  const progStop = guide.now ? Date.parse(guide.now.stop) / 1000 : 0;
  return (
    <div className="live-banner" role="status" aria-live="polite">
      <span className="live-banner-logo">
        <ChannelLogo channel={channel} />
      </span>
      <span className="live-banner-text">
        <span className="live-banner-eyebrow">
          {channel.num ? `${channel.num} · ` : ""}
          {channel.name}
        </span>
        <span className="live-banner-name">{guide.now?.title ?? channel.name}</span>
        {guide.now && (
          <span className="channel-now-bar live-now-bar">
            <span
              style={{
                width: `${Math.round(elapsed(progStart, progStop, replayAt) * 100)}%`,
              }}
            />
          </span>
        )}
        {(guide.now || guide.next) && (
          <span className="live-banner-times">
            {pausedAt !== undefined ? (
              t("En pause à {time}", { time: clock(pausedAt) })
            ) : replayAt !== undefined && guide.now ? (
              `${clock(replayAt)} / ${clock(guide.now.stop)} · ${t("← → 1 min")}`
            ) : (
              <>
                {guide.now ? `${clock(guide.now.start)} – ${clock(guide.now.stop)}` : ""}
                {guide.now && guide.next ? " · " : ""}
                {guide.next ? t("À suivre : {title}, {time}", { title: guide.next.title, time: clock(guide.next.start) }) : ""}
              </>
            )}
          </span>
        )}
        {guide.now?.description && <span className="live-now-desc">{guide.now.description}</span>}
        {!guide.now && <span className="muted live-banner-hint">{t("↑ ↓ chaîne précédente / suivante")}</span>}
      </span>
      {replayAt !== undefined ? (
        <button
          className="btn btn-more live-replay"
          onClick={(e) => {
            e.stopPropagation();
            onLive();
          }}
        >
          {t("Revenir au direct")}
        </button>
      ) : (
        onRestart && (
          <button
            className="btn btn-more live-replay"
            onClick={(e) => {
              e.stopPropagation();
              onRestart();
            }}
          >
            {t("↺ Reprendre au début")}
          </button>
        )
      )}
      <button
        ref={favButton}
        className={`btn btn-more live-fav${favorite ? " active" : ""}`}
        onClick={(e) => {
          e.stopPropagation();
          onFavorite();
        }}
        aria-pressed={favorite}
      >
        <Icon name="star" size={18} /> {favorite ? t("Favori") : t("Ajouter aux favoris")}
      </button>
    </div>
  );
}
