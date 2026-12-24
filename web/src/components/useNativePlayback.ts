import { useCallback, useEffect, useRef, type RefObject } from "react";
import { episodeCode } from "../api";
import { iosApp, nativeBest, nativeHas, type nativePlayer, type NativeResult } from "../device";
import { currentLang, t } from "../i18n";
import { playerParam } from "../playerid";
import { retryPosition } from "../retry";
import { preferredAudioLang, preferredSubtitleLang } from "../tracks";
import type { PlayInfo } from "./playerInfo";
import type { ReportCredits } from "./usePlaybackProgress";

/**
 * Playback handed to the application's player (TV, Android, iOS), which plays the original file; nothing happens in a
 * browser (native undefined). Returns what makes the next reload start it again, after an error.
 */
export function useNativePlayback({ native, info, resume, base, source, best, pid, id, episode, pattern, reload, quality, report, onNext, onExit, onError }: {
  native: ReturnType<typeof nativePlayer>;
  info: PlayInfo | null;
  /** Start position in seconds; undefined: not known yet. */
  resume: number | undefined;
  base: string;
  source: string;
  best: boolean;
  pid: number;
  id: number;
  episode?: number;
  pattern?: string;
  reload: number;
  /** Quality shown by the application (« 2160p · HDR10 »). */
  quality: string;
  report: RefObject<ReportCredits>;
  /** Undefined: no next episode. */
  onNext?: () => void;
  onExit: () => void;
  onError: (message: string) => void;
}): () => void {
  const nativeStarted = useRef(false);
  // Where the app's player stopped on an error: « Réessayer » starts there (the page itself has played nothing).
  const nativeFrom = useRef<number>(undefined);
  useEffect(() => {
    if (!native || !info || resume === undefined || nativeStarted.current) return;
    nativeStarted.current = true;
    const q = [source ? `source=${source}` : "", best ? nativeBest() : "", "direct=1", playerParam].filter(Boolean).join("&");
    // iOS application: its player (VLC) doesn't send the session cookie, it gets a playback token.
    const token = iosApp
      ? fetch(`/api/play-token?path=${encodeURIComponent(`${base}/stream`)}`)
          .then((r) => (r.ok ? (r.json() as Promise<{ token: string }>) : { token: "" }))
          .then((r) => (r.token ? `&t=${r.token}` : ""))
          .catch(() => "")
      : Promise.resolve("");
    const credits = nativeHas("credits");
    const events = nativeHas("creditsEvents");
    void token.then((tok) =>
      native.play(
        JSON.stringify({
          url: `${location.origin}${base}/stream?${q}${tok}`,
          title: info.title.name,
          subtitle: pattern ? t("Mire de test") : info.episode ? `${episodeCode(info.episode)}${info.episode.name ? ` · ${info.episode.name}` : ""}` : "",
          quality,
          startMs: Math.round((nativeFrom.current ?? resume) * 1000),
          durationMs: Math.round((info.duration || 0) * 1000),
          progressUrl: pid && !pattern ? `${location.origin}/api/profiles/${pid}/progress/${id}` : "",
          episode: episode ?? 0,
          audioLang: preferredAudioLang() ?? "",
          subtitleLang: preferredSubtitleLang() ?? "",
          lang: currentLang(),
          // Next episode: button in the native players' bar.
          frameRate: info.frameRate ?? 0,
          // Opening and end credits, when known and when the app draws them: -1 when
          // unknown.
          introStart: credits ? (info.intro?.start ?? -1) : -1,
          introEnd: credits ? (info.intro?.end ?? -1) : -1,
          creditsStart: credits ? (info.credits ?? -1) : -1,
          nextTitle: info.next ? `${episodeCode(info.next)}${info.next.name ? ` · ${info.next.name}` : ""}` : "",
          // What the viewer does around the credits, reported by the app's player itself (ticket #278).
          eventsUrl: events && pid && info.episode ? `${location.origin}/api/profiles/${pid}/credits-events` : "",
          seriesId: id,
          episodeUuid: info.episode?.uuid ?? "",
          season: info.episode?.season ?? 0,
        }),
      ),
    );
  }, [native, info, resume, base, source, best, pid, id, episode, pattern, reload]);

  // Back from the native player: next episode at the end of an episode, message on error, otherwise back to the page.
  const nativeDone = useRef<(r: NativeResult) => void>(() => {});
  nativeDone.current = (r: NativeResult) => {
    // Where the viewer left; « next » is reported by apps that report their own actions (creditsEvents).
    if (!r.error && !r.ended && r.position !== undefined && !(r.next && nativeHas("creditsEvents")))
      report.current(r.next ? "skip-credits" : "leave", r.position);
    if (r.error) {
      nativeFrom.current = retryPosition(nativeFrom.current ?? resume ?? 0, r.position);
      onError(r.error);
    } else if ((r.ended || r.next) && onNext) onNext();
    else onExit();
  };
  useEffect(() => {
    if (!native) return;
    const w = window as unknown as { kinoriaPlayerDone?: (json: string) => void };
    w.kinoriaPlayerDone = (json: string) => {
      try {
        nativeDone.current(JSON.parse(json) as NativeResult);
      } catch {
        nativeDone.current({});
      }
    };
    return () => {
      delete w.kinoriaPlayerDone;
    };
  }, [native]);

  return useCallback(() => void (nativeStarted.current = false), []);
}
