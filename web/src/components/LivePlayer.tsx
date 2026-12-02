import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { needsHLS, useHLS } from "../hls";
import { api, type Channel, type ChannelGroup, type Programme } from "../api";
import { useChannelFavorites } from "../favorites";
import { Icon } from "../icons";
import { ALL_CHANNELS, FAVORITES, livePath } from "../paths";
import { navigate } from "../router";
import { androidApp, nativePlayer, tvApp, type NativeResult } from "../device";
import { allChannels, ChannelLogo, clock, elapsed } from "./Live";
import { t } from "../i18n";

// Lecteur de TV en direct : plein écran, zapping dans la liste d'où l'on vient (catégorie ou favoris).
// ↑ / ↓ et les touches chaîne + / − de la télécommande changent de chaîne ; la chaîne ne s'ouvre qu'après une courte
// pause, pour ne pas ouvrir une connexion chez le fournisseur à chaque appui. OK affiche le bandeau (favori).

const ZAP_DELAY = 700;
const BANNER_TIME = 5000;

export function LivePlayer({ id, list, onExit }: { id: number; list: string; onExit: () => void }) {
  const [groups, setGroups] = useState<ChannelGroup[] | null>(null);
  const favorites = useChannelFavorites();
  const [shownId, setShownId] = useState(id); // chaîne affichée dans le bandeau (suit le zapping tout de suite)
  const [playingId, setPlayingId] = useState(id); // chaîne lue (après la pause de zapping)
  const [banner, setBanner] = useState(true);
  const [waiting, setWaiting] = useState(true);
  const [blocked, setBlocked] = useState(false); // démarrage automatique refusé (iPhone, iPad)
  const [error, setError] = useState<string>();
  const video = useRef<HTMLVideoElement>(null);
  const zapTimer = useRef<number>(undefined);
  const bannerTimer = useRef<number>(undefined);
  const favButton = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    const ac = new AbortController();
    api
      .live(ac.signal)
      .then((r) => setGroups(r.categories))
      .catch(() => {});
    return () => ac.abort();
  }, []);

  // Liste de zapping : la catégorie d'origine, les favoris, sinon toutes les chaînes.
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

  // Guide de la chaîne affichée (avec les résumés), relu à chaque zapping et toutes les minutes.
  const [guide, setGuide] = useState<{ now?: Programme; next?: Programme }>({});
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const t = window.setInterval(() => setTick((n) => n + 1), 60_000);
    return () => window.clearInterval(t);
  }, []);
  useEffect(() => {
    const ac = new AbortController();
    setGuide({});
    api
      .channelGuide(shownId, ac.signal)
      .then(setGuide)
      .catch(() => {});
    return () => ac.abort();
  }, [shownId, tick]);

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

  // Kinoria TV et Android : la chaîne est lue par le lecteur natif, telle quelle (son 5.1 d'origine, désentrelacement
  // par l'appareil) ; chaîne + / − (ou un glissement sur téléphone) reviennent ici pour zapper dans la même liste.
  const native = tvApp || androidApp ? nativePlayer() : undefined;
  const nativeFor = useRef(0);
  const nativeDone = useRef<(r: NativeResult & { zap?: number }) => void>(() => {});
  nativeDone.current = (r) => {
    if (r.zap && channels.length > 1) {
      const i = channels.findIndex((c) => c.id === playingId);
      const next = channels[(i + r.zap + channels.length) % channels.length];
      setShownId(next.id);
      setPlayingId(next.id);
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
    if (!native || !playingChannel || nativeFor.current === playingId) return;
    nativeFor.current = playingId;
    setError(undefined);
    native.play(
      JSON.stringify({
        url: `${location.origin}/api/live/${playingId}/stream?direct=1`,
        title: playingChannel.name,
        subtitle: guide.now?.title ?? "",
        live: true,
      }),
    );
  }, [native, playingChannel, playingId, guide.now?.title]);

  // Nouvelle chaîne : on repart d'un lecteur vide. L'ancien flux est coupé explicitement (sinon le navigateur peut
  // garder sa requête ouverte un moment, et avec elle la connexion chez le fournisseur).
  const src = native ? undefined : `/api/live/${playingId}/stream`;
  // Safari, iPhone, iPad : la chaîne passe par une session HLS (voir hls.ts).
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
    // Le lecteur ne donne pas le message du serveur : on le relit (refus immédiat, sans flux, s'il y en a un).
    const ac = new AbortController();
    if (!src) return;
    try {
      const r = await fetch(src, { signal: ac.signal });
      if (!r.ok) {
        setError((await r.text()).trim() || t("Chaîne indisponible."));
        return;
      }
    } catch {
      /* réseau */
    } finally {
      ac.abort();
    }
    setError(t("Cette chaîne ne peut pas être lue ici (format de diffusion non pris en charge par ce lecteur)."));
  }, [src]);

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.altKey || e.ctrlKey || e.metaKey) return;
      const onButton = (document.activeElement as HTMLElement | null)?.closest(".live-banner") != null;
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
            break; // OK sur le bouton du bandeau : le bouton s'en charge
          }
          e.preventDefault();
          showBanner();
          window.setTimeout(() => favButton.current?.focus(), 0);
          break;
        case "k":
          e.preventDefault();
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
  }, [zap, showBanner, onExit]);

  const fav = shown ? favorites.has(shown.id) : false;

  return (
    <div className={`player live-player${banner ? "" : " hide-ui"}`} data-nav-seek onMouseMove={showBanner} onClick={showBanner}>
      <video
        ref={video}
        autoPlay
        playsInline
        onPlaying={() => {
          setWaiting(false);
          setBlocked(false);
        }}
        onTimeUpdate={() => setWaiting(false)} // « waiting » n'est pas toujours suivi de « playing »
        onWaiting={() => setWaiting(true)}
        onError={() => video.current?.getAttribute("src") && void onError()}
        // Un direct ne se termine pas : une fin de flux est une coupure (lecture arrêtée, panne), on l'explique.
        onEnded={() => video.current?.getAttribute("src") && void onError()}
      />
      {waiting && !error && !blocked && <div className="player-spinner" role="status" aria-label={t("Chargement")} />}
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
        <span className="live-badge">{t("EN DIRECT")}</span>
      </div>
      {shown && (
        <div className="live-banner" role="status" aria-live="polite">
          <span className="live-banner-logo">
            <ChannelLogo channel={shown} />
          </span>
          <span className="live-banner-text">
            {shown.num ? <span className="channel-num">{shown.num}</span> : null}
            <span className="live-banner-name">{shown.name}</span>
            {guide.now ? (
              <span className="live-now">
                <span className="live-now-time">
                  {clock(guide.now.start)} – {clock(guide.now.stop)}
                </span>
                <span className="live-now-title">{guide.now.title}</span>
                <span className="channel-now-bar live-now-bar">
                  <span
                    style={{
                      width: `${Math.round(elapsed(Date.parse(guide.now.start) / 1000, Date.parse(guide.now.stop) / 1000) * 100)}%`,
                    }}
                  />
                </span>
                {guide.now.description && <span className="live-now-desc">{guide.now.description}</span>}
              </span>
            ) : (
              <span className="muted live-banner-hint">{t("↑ ↓ chaîne précédente / suivante")}</span>
            )}
            {guide.next && (
              <span className="muted live-next">
                {t("Ensuite {time}", { time: clock(guide.next.start) })} · {guide.next.title}
              </span>
            )}
          </span>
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
