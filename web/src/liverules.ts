// Rules of live TV that need no browser (tested in test/liverules.test.ts). Types only are imported: node runs this
// file as is.
import type { Channel, ChannelGroup } from "./api";

/** A programme of the channel played from the provider's archive: its start, and where it is played from (Unix seconds). */
export interface Replay {
  start: number;
  from: number;
}

/** Seconds the arrows move a replayed programme: the provider's archive is cut by the minute. */
export const REPLAY_STEP = 60;

/** All channels, in the provider's numbering order (channels without a number at the end). */
export function allChannels(groups: ChannelGroup[]): Channel[] {
  const n = (c: Channel) => c.num || Number.MAX_SAFE_INTEGER;
  return groups.flatMap((g) => g.channels).sort((a, b) => n(a) - n(b));
}

/** Elapsed fraction of a programme, between 0 and 1. */
export function elapsed(start: number, stop: number, now = Date.now() / 1000) {
  return stop > start ? Math.min(1, Math.max(0, (now - start) / (stop - start))) : 0;
}

/**
 * Channels zapped through from channel id: all of them, the favourites if it is one of them, or its category (name);
 * all of them when the list is unknown or empty.
 */
export function zapList(groups: ChannelGroup[], list: { all: boolean; favorites?: number[]; name: string }, id: number): Channel[] {
  const all = allChannels(groups);
  if (list.all) return all;
  if (list.favorites) {
    const byId = new Map(all.map((c) => [c.id, c]));
    const favs = list.favorites.map((f) => byId.get(f)).filter((c): c is Channel => !!c);
    if (favs.some((c) => c.id === id)) return favs;
  }
  const g = groups.find((x) => x.name === list.name);
  return g && g.channels.length ? g.channels : all;
}

/** Channel step places after id, round the list; undefined when there is no other one. */
export function neighbour(channels: Channel[], id: number, step: number): Channel | undefined {
  if (channels.length < 2) return undefined;
  const i = channels.findIndex((c) => c.id === id);
  return channels[(i + step + channels.length) % channels.length];
}

/** Address of a channel's stream, or of a replayed programme; extra: other parameters. */
export function streamPath(id: number, replay: Replay | null, extra = ""): string {
  if (replay) return `/api/live/${id}/replay?start=${replay.start}&from=${replay.from}${extra ? `&${extra}` : ""}`;
  return `/api/live/${id}/stream${extra ? `?${extra}` : ""}`;
}

/** Replay moved by delta seconds from the position reached, inside the programme (it ends at stop). */
export function moveReplay(replay: Replay, position: number, delta: number, stop: number): Replay {
  return { start: replay.start, from: Math.round(Math.min(Math.max(replay.from + position + delta, replay.start), stop - REPLAY_STEP)) };
}

export type LiveKey = "previous" | "next" | "ok" | "show" | "back" | "forward" | "pause" | "exit";

/** What a key does; undefined: nothing. onButton: a button is selected (banner, error, back), OK and ← → belong to it. */
export function liveKey(key: string, onButton: boolean): LiveKey | undefined {
  switch (key) {
    case "ArrowUp":
    case "PageDown":
      return "previous";
    case "ArrowDown":
    case "PageUp":
      return "next";
    case "Enter":
    case " ":
      return onButton ? "show" : "ok";
    case "ArrowLeft":
      return onButton ? undefined : "back";
    case "ArrowRight":
      return onButton ? undefined : "forward";
    case "k":
      return "pause";
    case "Escape":
      return "exit";
  }
}
