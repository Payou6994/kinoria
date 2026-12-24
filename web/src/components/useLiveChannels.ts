import { useEffect, useMemo, useState } from "react";
import { api, type Channel, type ChannelGroup } from "../api";
import { zapList } from "../liverules";
import { ALL_CHANNELS, FAVORITES } from "../paths";
import type { ChannelGuide } from "./LiveBanner";

/** Zapping list: the original category, favourites, otherwise all channels. */
export function useZapList({ id, list, favorites }: { id: number; list: string; favorites: number[] }): Channel[] {
  const [groups, setGroups] = useState<ChannelGroup[] | null>(null);
  useEffect(() => {
    const ac = new AbortController();
    api
      .live(ac.signal)
      .then((r) => setGroups(r.categories))
      .catch(() => {});
    return () => ac.abort();
  }, []);
  return useMemo(
    () => zapList(groups ?? [], { all: list === ALL_CHANNELS, favorites: list === FAVORITES ? favorites : undefined, name: list }, id),
    [groups, list, favorites, id],
  );
}

/**
 * Guide of the displayed channel (with synopses), re-read on each zap and every minute; replayStart: start of the
 * programme being replayed on the channel played. A zap must not hand the previous channel's programme to the player:
 * see ChannelGuide.channel.
 */
export function useChannelGuide({ shownId, playingId, replayStart }: { shownId: number; playingId: number; replayStart?: number }): ChannelGuide {
  const [guide, setGuide] = useState<ChannelGuide>({});
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const t = window.setInterval(() => setTick((n) => n + 1), 60_000);
    return () => window.clearInterval(t);
  }, []);
  useEffect(() => {
    const ac = new AbortController();
    setGuide({});
    api
      .channelGuide(shownId, ac.signal, shownId === playingId ? replayStart : undefined)
      .then((g) => setGuide({ ...g, channel: shownId }))
      .catch(() => {});
    return () => ac.abort();
  }, [shownId, tick, replayStart, playingId]);
  return guide;
}
