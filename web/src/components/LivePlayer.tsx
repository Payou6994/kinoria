import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { browserPlaysHEVC } from "../hevc";
import { needsHLS, useHLS } from "../hls";
import { api, type Channel, type ChannelGroup, type Programme } from "../api";
import { useChannelFavorites } from "../favorites";
import { Icon } from "../icons";
import { ALL_CHANNELS, FAVORITES, livePath } from "../paths";
import { navigate } from "../router";
import { androidApp, iosApp, nativePlayer, tvApp, type NativeResult } from "../device";
import { ChannelLogo, clock } from "./Channel";
import { allChannels, elapsed } from "./Live";
import { currentLang, t } from "../i18n";

// Live TV player: full screen, zapping within the list we came from (category or favourites).
// ↑ / ↓ and the remote's channel + / − keys change channel; the channel only opens after a short
// pause, so as not to open a provider connection on every key press. OK shows the banner (favourite).

const ZAP_DELAY = 700;
const BANNER_TIME = 5000;

/** Seconds the arrows move a replayed programme: the provider's archive is cut by the minute. */
const REPLAY_STEP = 60;

const iso = (unix: number) => new Date(unix * 1000).toISOString();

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
  const [groups, setGroups] = useState<ChannelGroup[] | null>(null);
  const favorites = useChannelFavorites();
  const [shownId, setShownId] = useState(id); // channel shown in the banner (follows zapping immediately)
  const [playingId, setPlayingId] = useState(id); // channel being played (after the zapping pause)
  const [banner, setBanner] = useState(true);
  const [waiting, setWaiting] = useState(true);
  const [blocked, setBlocked] = useState(false); // autoplay refused (iPhone, iPad)
  const [error, setError] = useState<string>();
  const video = useRef<HTMLVideoElement>(null);
  const zapTimer = useRef<number>(undefined);
  const bannerTimer = useRef<number>(undefined);
  const favButton = useRef<HTMLButtonElement>(null);
  // Replay (ticket #228): a programme of the channel played from the provider's archive, from « from » (Unix seconds).
  const [replay, setReplay] = useState<{ start: number; from: number } | null>(
    replayStart ? { start: replayStart, from: Math.max(replayStart, replayFrom) } : null,
  );
  const [position, setPosition] = useState(0); // seconds played since « from »
  // Live TV paused on an archived channel (ticket #229): the stream stops (its connection freed) and resumes from
  // the archive at the paused minute; start: the programme airing then.
  const [paused, setPaused] = useState<{ at: number; start: number } | null>(null);
  const [still, setStill] = useState<string>(); // last picture before the pause, kept on screen

  useEffect(() => {
    const ac = new AbortController();
    api
      .live(ac.signal)
      .then((r) => setGroups(r.categories))
      .catch(() => {});
    return () => ac.abort();
  }, []);

  // Zapping list: the original category, favourites, otherwise all channels.
  const channels = useMemo<Channel[]>(() => {
    const all = allChannels(groups ?? []);
    if (list === ALL_CHANNELS) return all;
    if (list === FAVORITES) {
      const byId = new Map(all.map((c) => [c.id, c]));
      const favs = favorites.ids.map((f) => byId.get(f)).filter((c): c is Channel => !!c);
      if (favs.some((c) => c.id === id)) return favs;
    }
    const g = groups?.find((x) => x.name === list);
    return g && g.channels.length ? g.channels : all;
  }, [groups, list, favorites.ids, id]);
  const shown = channels.find((c) => c.id === shownId);

  // Guide of the displayed channel (with synopses), re-read on each zap and every minute.
  // channel: the channel this guide belongs to (a zap must not hand the previous channel's programme to the player).
  const [guide, setGuide] = useState<{ now?: Programme; next?: Programme; channel?: number }>({});
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const t = window.setInterval(() => setTick((n) => n + 1), 60_000);
    return () => window.clearInterval(t);
  }, []);
  useEffect(() => {
    const ac = new AbortController();
    setGuide({});
    api
      .channelGuide(shownId, ac.signal, replay && shownId === playingId ? replay.start : undefined)
      .then((g) => setGuide({ ...g, channel: shownId }))
      .catch(() => {});
    return () => ac.abort();
  }, [shownId, tick, replay?.start, playingId]);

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

  const zap = useCallback(
    (step: number) => {
      if (channels.length < 2) return;
      const i = channels.findIndex((c) => c.id === shownId);
      const next = channels[(i + step + channels.length) % channels.length];
      setShownId(next.id);
      setReplay(null); // another channel: its live broadcast
      setPaused(null);
      showBanner();
      window.clearTimeout(zapTimer.current);
      zapTimer.current = window.setTimeout(() => {
        setPlayingId(next.id);
        navigate(livePath(next.id, list), { replace: true });
      }, ZAP_DELAY);
    },
    [channels, shownId, list, showBanner],
  );
  useEffect(() => () => window.clearTimeout(zapTimer.current), []);

  // Kinoria TV, Android and iOS apps: the channel is played by the native player, as is (original 5.1 audio,
  // deinterlacing by the device); channel + / − (or a swipe on a phone) come back here to zap within the same list.
  const native = tvApp || androidApp || iosApp ? nativePlayer() : undefined;
  const nativeFor = useRef("");
  const [again, setAgain] = useState(0); // the app's player is started again on the same channel
  const nativeDone = useRef<(r: NativeResult & { zap?: number }) => void>(() => {});
  nativeDone.current = (r) => {
    if (r.zap && channels.length < 2) {
      nativeFor.current = ""; // the only channel of its list: it goes on
      setReplay(null);
      setAgain((n) => n + 1);
    } else if (r.zap) {
      const i = channels.findIndex((c) => c.id === playingId);
      const next = channels[(i + r.zap + channels.length) % channels.length];
      setShownId(next.id);
      setPlayingId(next.id);
      setReplay(null); // another channel: its live broadcast, not its past at the time of the programme left
      setPaused(null);
      navigate(livePath(next.id, list), { replace: true });
    } else if (r.error) {
      setWaiting(false);
      setError(r.error);
    } else onExit();
  };
  useEffect(() => {
    if (!native) return;
    const w = window as unknown as { kinoriaPlayerDone?: (json: string) => void };
    w.kinoriaPlayerDone = (json: string) => {
      try {
        nativeDone.current(JSON.parse(json) as NativeResult & { zap?: number });
      } catch {
        nativeDone.current({});
      }
    };
    return () => {
      delete w.kinoriaPlayerDone;
    };
  }, [native]);
  const playingChannel = channels.find((c) => c.id === playingId);
  useEffect(() => {
    const what = `${playingId}:${replay?.from ?? 0}`;
    if (!native || !playingChannel || nativeFor.current === what) return;
    nativeFor.current = what;
    setError(undefined);
    native.play(
      JSON.stringify({
        url: replay
          ? `${location.origin}/api/live/${playingId}/replay?start=${replay.start}&from=${replay.from}&direct=1`
          : `${location.origin}/api/live/${playingId}/stream?direct=1`,
        title: playingChannel.name,
        subtitle: guide.channel === playingId ? (guide.now?.title ?? "") : "",
        live: true,
        lang: currentLang(),
        // Channel banner of the native player: number, logo and guide (re-read by the player every minute).
        number: playingChannel.num ?? 0,
        logoUrl: playingChannel.logo ? `${location.origin}/api/live/${playingId}/logo` : "",
        guideUrl: `${location.origin}/api/live/${playingId}/guide`,
      }),
    );
  }, [native, playingChannel, playingId, guide.now?.title, replay, again]);

  // New channel: start again from an empty player. The old stream is cut explicitly (otherwise the browser may
  // keep its request open for a while, and with it the provider connection).
  // hevc=0: an HEVC channel is converted by the server's GPU, like interlaced or MPEG-2 channels.
  const hevc = browserPlaysHEVC() ? "" : "hevc=0";
  const src =
    native || paused
      ? undefined
      : replay
      ? `/api/live/${playingId}/replay?start=${replay.start}&from=${replay.from}${hevc ? `&${hevc}` : ""}`
      : `/api/live/${playingId}/stream${hevc ? `?${hevc}` : ""}`;
  // Safari, iPhone, iPad: the channel goes through an HLS session (see hls.ts).
  const hls = useHLS(src, needsHLS());
  useEffect(() => {
    if (hls.error) {
      setWaiting(false);
      setError(hls.error);
    }
  }, [hls.error]);
  const playable = hls.url;
  useEffect(() => {
    setWaiting(true);
    setError(undefined);
    setPosition(0);
    const v = video.current;
    if (!v || !playable) return;
    v.src = playable;
    setBlocked(false);
    v.play().catch((err: unknown) => {
      if (err instanceof DOMException && err.name === "NotAllowedError") {
        setBlocked(true);
        setWaiting(false);
      }
    });
    return () => {
      v.pause();
      v.removeAttribute("src");
      v.load();
    };
  }, [playable]);
  const onError = useCallback(async () => {
    setWaiting(false);
    // The player doesn't expose the server's message: fetch it again (immediate refusal, no stream, if there is one).
    const ac = new AbortController();
    if (!src) return;
    try {
      const r = await fetch(src, { signal: ac.signal });
      if (!r.ok) {
        setError((await r.text()).trim() || t("Chaîne indisponible."));
        return;
      }
    } catch {
      /* network */
    } finally {
      ac.abort();
    }
    setError(t("Cette chaîne ne peut pas être lue ici (format de diffusion non pris en charge par ce lecteur)."));
  }, [src]);

  // Programme being replayed: its start and end (guide read at its start), and where playback is in it.
  const progStart = guide.now ? Date.parse(guide.now.start) / 1000 : 0;
  const progStop = guide.now ? Date.parse(guide.now.stop) / 1000 : 0;
  const at = replay ? replay.from + position : 0;
  // Pause and rewind of a live archived channel (ticket #229): no disk buffer, the provider's archive.
  const archived = !replay && !!shown?.archive && shown.id === playingId && !!guide.now && guide.channel === shown.id;
  const pauseLive = useCallback(() => {
    if (paused) {
      setReplay({ start: paused.start, from: paused.at });
      setPaused(null);
    } else if (archived) {
      // The picture stays on screen while the stream is closed (same-origin video: the canvas can read it).
      const v = video.current;
      if (v && v.videoWidth) {
        const c = document.createElement("canvas");
        c.width = v.videoWidth;
        c.height = v.videoHeight;
        c.getContext("2d")?.drawImage(v, 0, 0);
        try {
          setStill(c.toDataURL("image/jpeg", 0.85));
        } catch {
          setStill(undefined);
        }
      }
      setPaused({ at: Math.floor(Date.now() / 1000), start: progStart });
    }
    showBanner();
  }, [paused, archived, progStart, showBanner]);
  const rewindLive = useCallback(() => {
    if (!archived) return;
    setReplay({ start: progStart, from: Math.max(progStart, Math.floor(Date.now() / 1000) - REPLAY_STEP) });
    showBanner();
  }, [archived, progStart, showBanner]);

  const seek = useCallback(
    (delta: number) => {
      if (!replay || !progStop) return;
      const from = Math.round(Math.min(Math.max(replay.from + position + delta, replay.start), progStop - REPLAY_STEP));
      setReplay({ start: replay.start, from });
      showBanner();
    },
    [replay, position, progStop, showBanner],
  );

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.altKey || e.ctrlKey || e.metaKey) return;
      // OK on a button (banner, error, back) belongs to it; previously, « Réessayer » after an
      // error moved the focus to the favourite button instead.
      const onButton = (document.activeElement as HTMLElement | null)?.closest(".live-banner, .player-error, .player-top, .player-start") != null;
      switch (e.key) {
        case "ArrowUp":
        case "PageDown":
          e.preventDefault();
          zap(-1);
          break;
        case "ArrowDown":
        case "PageUp":
          e.preventDefault();
          zap(1);
          break;
        case "Enter":
        case " ":
          if (onButton) {
            showBanner();
            break; // OK on the banner button: the button handles it
          }
          e.preventDefault();
          showBanner();
          window.setTimeout(() => favButton.current?.focus(), 0);
          break;
        case "ArrowLeft":
        case "ArrowRight":
          if (onButton) break;
          if (replay) {
            e.preventDefault();
            seek(e.key === "ArrowRight" ? REPLAY_STEP : -REPLAY_STEP);
          } else if (e.key === "ArrowLeft" && archived) {
            e.preventDefault();
            rewindLive();
          }
          break;
        case "k":
          e.preventDefault();
          if (paused || archived) {
            pauseLive();
            break;
          }
          if (video.current?.paused) void video.current.play();
          else video.current?.pause();
          showBanner();
          break;
        case "Escape":
          e.preventDefault();
          onExit();
          break;
      }
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [zap, showBanner, onExit, replay, seek, paused, archived, pauseLive, rewindLive]);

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
        onError={() => video.current?.getAttribute("src") && void onError()}
        // A live stream doesn't end: an end of stream is a cut (playback stopped, failure), explain it. A replayed
        // programme ends: back to the channel's live broadcast.
        onEnded={() => (replay ? setReplay(null) : video.current?.getAttribute("src") && void onError())}
      />
      {waiting && !error && !blocked && !paused && <div className="player-spinner" role="status" aria-label={t("Chargement")} />}
      {paused && !error && (
        <button className="player-start" onClick={pauseLive} aria-label={t("Reprendre la lecture")}>
          <Icon name="play" size={44} />
        </button>
      )}
      {blocked && !error && (
        <button className="player-start" onClick={() => void video.current?.play()} aria-label={t("Lancer la lecture")}>
          <Icon name="play" size={44} />
        </button>
      )}
      {error && (
        <div className="player-error" role="alert" data-nav-row>
          <p>{error}</p>
          <div className="player-error-actions">
            <button className="btn btn-play" onClick={() => location.reload()} autoFocus data-nav-item>
              {t("Réessayer")}
            </button>
            <button className="btn btn-more" onClick={onExit} data-nav-item>
              {t("Retour aux chaînes")}
            </button>
          </div>
        </div>
      )}
      <div className="player-top">
        <button className="player-btn" onClick={onExit} aria-label={t("Retour aux chaînes")}>
          <Icon name="left" size={28} />
        </button>
        <span className={`live-badge${replay ? " replay" : ""}`}>{replay ? t("REVOIR") : t("EN DIRECT")}</span>
      </div>
      {shown && (
        <div className="live-banner" role="status" aria-live="polite">
          <span className="live-banner-logo">
            <ChannelLogo channel={shown} />
          </span>
          <span className="live-banner-text">
            <span className="live-banner-eyebrow">
              {shown.num ? `${shown.num} · ` : ""}
              {shown.name}
            </span>
            <span className="live-banner-name">{guide.now?.title ?? shown.name}</span>
            {guide.now && (
              <span className="channel-now-bar live-now-bar">
                <span
                  style={{
                    width: `${Math.round((replay && progStop > progStart ? Math.min(1, Math.max(0, (at - progStart) / (progStop - progStart))) : elapsed(progStart, progStop)) * 100)}%`,
                  }}
                />
              </span>
            )}
            {(guide.now || guide.next) && (
              <span className="live-banner-times">
                {paused ? (
                  t("En pause à {time}", { time: clock(paused.at) })
                ) : replay && guide.now ? (
                  `${clock(iso(at))} / ${clock(guide.now.stop)} · ${t("← → 1 min")}`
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
          {replay ? (
            <button
              className="btn btn-more live-replay"
              onClick={(e) => {
                e.stopPropagation();
                setReplay(null);
                showBanner();
              }}
            >
              {t("Revenir au direct")}
            </button>
          ) : (
            shown.archive &&
            guide.now &&
            guide.channel === shown.id &&
            shown.id === playingId && (
              <button
                className="btn btn-more live-replay"
                onClick={(e) => {
                  e.stopPropagation();
                  setReplay({ start: progStart, from: progStart });
                  showBanner();
                }}
              >
                {t("↺ Reprendre au début")}
              </button>
            )
          )}
          <button
            ref={favButton}
            className={`btn btn-more live-fav${fav ? " active" : ""}`}
            onClick={(e) => {
              e.stopPropagation();
              favorites.toggle(shown.id);
              showBanner();
            }}
            aria-pressed={fav}
          >
            <Icon name="star" size={18} /> {fav ? t("Favori") : t("Ajouter aux favoris")}
          </button>
        </div>
      )}
    </div>
  );
}
