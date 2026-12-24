import { useEffect, useRef, useState } from "react";
import type { Channel } from "../api";
import type { nativePlayer, NativeResult } from "../device";
import { currentLang } from "../i18n";
import { streamPath, type Replay } from "../liverules";
import { useNativeResult } from "./useNativeResult";

/**
 * Kinoria TV, Android and iOS apps: the channel is played by the native player, as is (original 5.1 audio,
 * deinterlacing by the device); channel + / − (or a swipe on a phone) come back here to zap within the same list.
 */
export function useNativeLive({ native, channel, replay, subtitle, onStart, onZap, onExit, onError }: {
  native: ReturnType<typeof nativePlayer>;
  /** Channel to play; undefined: not known yet. */
  channel: Channel | undefined;
  replay: Replay | null;
  subtitle: string;
  onStart: () => void;
  /** Changes channel; false: it is the only one of its list, which goes on. */
  onZap: (step: number) => boolean;
  onExit: () => void;
  onError: (message: string) => void;
}) {
  const nativeFor = useRef("");
  const [again, setAgain] = useState(0); // the app's player is started again on the same channel
  useNativeResult<NativeResult & { zap?: number }>(native, (r) => {
    if (r.zap) {
      if (onZap(r.zap)) return;
      nativeFor.current = "";
      setAgain((n) => n + 1);
    } else if (r.error) onError(r.error);
    else onExit();
  });
  useEffect(() => {
    const what = `${channel?.id}:${replay?.from ?? 0}`;
    if (!native || !channel || nativeFor.current === what) return;
    nativeFor.current = what;
    onStart();
    native.play(
      JSON.stringify({
        url: `${location.origin}${streamPath(channel.id, replay, "direct=1")}`,
        title: channel.name,
        subtitle,
        live: true,
        // Archive: the application shows « Revoir » and the progress from there (0: live broadcast).
        replayFrom: replay?.from ?? 0,
        lang: currentLang(),
        // Channel banner of the native player: number, logo and guide (re-read by the player every minute).
        number: channel.num ?? 0,
        logoUrl: channel.logo ? `${location.origin}/api/live/${channel.id}/logo` : "",
        guideUrl: `${location.origin}/api/live/${channel.id}/guide${replay ? `?at=${replay.start}` : ""}`,
      }),
    );
  }, [native, channel, subtitle, replay, again]);
}
