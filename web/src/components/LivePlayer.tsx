import { useCallback, useEffect, useRef, useState } from "react";
import { browserPlaysHEVC } from "../hevc";
import { useChannelFavorites } from "../favorites";
import { Icon } from "../icons";
import { liveKey, moveReplay, neighbour, REPLAY_STEP, streamPath } from "../liverules";
import { livePath } from "../paths";
import { navigate } from "../router";
import { androidApp, iosApp, nativePlayer, tvApp } from "../device";
import { LiveBanner } from "./LiveBanner";
import { PlayerError } from "./PlayerError";
import { useChannelGuide, useZapList } from "./useLiveChannels";
import { useLiveStream } from "./useLiveStream";
import { useNativeLive } from "./useNativeLive";
import { useTimeshift } from "./useTimeshift";
import { t } from "../i18n";

// Live TV player: full screen, zapping within the list we came from (category or favourites).
// ↑ / ↓ and the remote's channel + / − keys change channel; the channel only opens after a short
// pause, so as not to open a provider connection on every key press. OK shows the banner (favourite).

const ZAP_DELAY = 700;
const BANNER_TIME = 5000;

export function LivePlayer({
  id,
  list,
  replay: replayStart = 0,
  replayFrom = 0,
  onExit,
}: {
  id: number;
  list: string;
  replay?: number;
  replayFrom?: number;
  onExit: () => void;
}) {
  const favorites = useChannelFavorites();
  const [shownId, setShownId] = useState(id); // channel shown in the banner (follows zapping immediately)
  const [playingId, setPlayingId] = useState(id); // channel being played (after the zapping pause)
  const [banner, setBanner] = useState(true);
  const video = useRef<HTMLVideoElement>(null);
  const zapTimer = useRef<number>(undefined);
  const bannerTimer = useRef<number>(undefined);
  const favButton = useRef<HTMLButtonElement>(null);
  const { replay, playFrom, paused, still, pause, resume, goLive } = useTimeshift(video, replayStart, replayFrom);

  const channels = useZapList({ id, list, favorites: favorites.ids });
  const shown = channels.find((c) => c.id === shownId);
  const guide = useChannelGuide({ shownId, playingId, replayStart: replay?.start });

  const showBanner = useCallback(() => {
    setBanner(true);
    window.clearTimeout(bannerTimer.current);
    bannerTimer.current = window.setTimeout(() => {
      setBanner(false);
      (document.activeElement as HTMLElement | null)?.blur();
    }, BANNER_TIME);
  }, []);
  useEffect(() => {
    showBanner();
    return () => window.clearTimeout(bannerTimer.current);
  }, [showBanner]);

  const zap = (step: number) => {
    const next = neighbour(channels, shownId, step);
    if (!next) return;
    setShownId(next.id);
    showBanner();
    window.clearTimeout(zapTimer.current);
    zapTimer.current = window.setTimeout(() => {
      // Together with the channel: before it, the live broadcast of the channel being left was opened at the provider.
      goLive();
      setPlayingId(next.id);
      navigate(livePath(next.id, list), { replace: true });
    }, ZAP_DELAY);
  };
  useEffect(() => () => window.clearTimeout(zapTimer.current), []);

  const native = tvApp || androidApp || iosApp ? nativePlayer() : undefined;
  // hevc=0: an HEVC channel is converted by the server's GPU, like interlaced or MPEG-2 channels.
  const hevc = browserPlaysHEVC() ? "" : "hevc=0";
  const src = native || paused ? undefined : streamPath(playingId, replay, hevc);
  const { waiting, setWaiting, blocked, setBlocked, error, setError, fail, position, setPosition, explainStop } = useLiveStream(video, src);
  useNativeLive({
    native,
    channel: channels.find((c) => c.id === playingId),
    replay,
    subtitle: guide.channel === playingId ? (guide.now?.title ?? "") : "",
    onStart: () => setError(undefined),
    onZap: (step) => {
      goLive(); // another channel: its live broadcast, not its past at the time of the programme left
      const next = neighbour(channels, playingId, step);
      if (!next) return false;
      setShownId(next.id);
      setPlayingId(next.id);
      navigate(livePath(next.id, list), { replace: true });
      return true;
    },
    onExit,
    onError: fail,
  });

  // Programme being replayed: its start and end (guide read at its start), and where playback is in it.
  const progStart = guide.now ? Date.parse(guide.now.start) / 1000 : 0;
  const progStop = guide.now ? Date.parse(guide.now.stop) / 1000 : 0;
  // While zapping, the replay or the pause of the channel being left is no longer shown nor controlled.
  const zapping = shownId !== playingId;
  const replaying = zapping ? null : replay;
  const pausedHere = zapping ? null : paused;
  // Pause and rewind of a live channel: only when its programme is in the provider's archive.
  const archived = !replaying && !!shown?.archive && !zapping && !!guide.now && guide.channel === shown.id;
  const pauseLive = () => {
    if (pausedHere) resume();
    else if (archived) pause(progStart);
    showBanner();
  };

  const onKey = useRef<(e: KeyboardEvent) => void>(() => {});
  onKey.current = (e) => {
    if (e.altKey || e.ctrlKey || e.metaKey) return;
    // OK on a button (banner, error, back) belongs to it; previously, « Réessayer » after an
    // error moved the focus to the favourite button instead.
    const onButton = (document.activeElement as HTMLElement | null)?.closest(".live-banner, .player-error, .player-top, .player-start") != null;
    const action = liveKey(e.key, onButton);
    if (action === "previous" || action === "next") {
      e.preventDefault();
      zap(action === "next" ? 1 : -1);
    } else if (action === "show") showBanner();
    else if (action === "ok") {
      e.preventDefault();
      showBanner();
      window.setTimeout(() => favButton.current?.focus(), 0);
    } else if ((action === "back" || action === "forward") && replaying) {
      e.preventDefault();
      if (!progStop) return;
      playFrom(moveReplay(replaying, position, action === "forward" ? REPLAY_STEP : -REPLAY_STEP, progStop));
      showBanner();
    } else if (action === "back" && archived) {
      e.preventDefault();
      playFrom({ start: progStart, from: Math.max(progStart, Math.floor(Date.now() / 1000) - REPLAY_STEP) });
      showBanner();
    } else if (action === "pause") {
      e.preventDefault();
      if (pausedHere || archived) return pauseLive();
      if (video.current?.paused) void video.current.play();
      else video.current?.pause();
      showBanner();
    } else if (action === "exit") {
      e.preventDefault();
      onExit();
    }
  };
  useEffect(() => {
    const key = (e: KeyboardEvent) => onKey.current(e);
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, []);

  const fav = shown ? favorites.has(shown.id) : false;

  return (
    <div className={`player live-player${banner ? "" : " hide-ui"}`} data-nav-seek onMouseMove={showBanner} onClick={showBanner}>
      <video
        ref={video}
        poster={paused ? still : undefined}
        autoPlay
        playsInline
        onPlaying={() => {
          setWaiting(false);
          setBlocked(false);
        }}
        onTimeUpdate={() => {
          setWaiting(false); // "waiting" is not always followed by "playing"
          if (replay && video.current) setPosition(video.current.currentTime);
        }}
        onWaiting={() => setWaiting(true)}
        onError={() => void explainStop()}
        // A live stream doesn't end: an end of stream is a cut (playback stopped, failure), explain it. A replayed
        // programme ends: back to the channel's live broadcast.
        onEnded={() => (replay ? goLive() : void explainStop())}
      />
      {waiting && !error && !blocked && !pausedHere && <div className="player-spinner" role="status" aria-label={t("Chargement")} />}
      {pausedHere && !error && (
        <button className="player-start" onClick={pauseLive} aria-label={t("Reprendre la lecture")}>
          <Icon name="play" size={44} />
        </button>
      )}
      {blocked && !error && (
        <button className="player-start" onClick={() => void video.current?.play()} aria-label={t("Lancer la lecture")}>
          <Icon name="play" size={44} />
        </button>
      )}
      {error && <PlayerError message={error} back={t("Retour aux chaînes")} onRetry={() => location.reload()} onExit={onExit} />}
      <div className="player-top">
        <button className="player-btn" onClick={onExit} aria-label={t("Retour aux chaînes")}>
          <Icon name="left" size={28} />
        </button>
        <span className={`live-badge${replaying ? " replay" : ""}`}>{replaying ? t("REVOIR") : t("EN DIRECT")}</span>
      </div>
      {shown && (
        <LiveBanner
          channel={shown}
          guide={guide}
          replayAt={replaying ? replaying.from + position : undefined}
          pausedAt={pausedHere?.at}
          favorite={fav}
          favButton={favButton}
          onLive={() => {
            goLive();
            showBanner();
          }}
          onRestart={
            archived
              ? () => {
                  playFrom({ start: progStart, from: progStart });
                  showBanner();
                }
              : undefined
          }
          onFavorite={() => {
            favorites.toggle(shown.id);
            showBanner();
          }}
        />
      )}
    </div>
  );
}
