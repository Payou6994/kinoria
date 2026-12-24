// Rules of live TV: node --test (npm test).
import assert from "node:assert/strict";
import { test } from "node:test";
import type { Channel, ChannelGroup } from "../src/api.ts";
import { allChannels, elapsed, liveKey, moveReplay, neighbour, streamPath, zapList } from "../src/liverules.ts";

const ch = (id: number, num?: number) => ({ id, num, name: `C${id}` }) as Channel;
const groups = [
  { name: "News", channels: [ch(3, 30), ch(1, 10)] },
  { name: "Sport", channels: [ch(4), ch(2, 20)] },
  { name: "Empty", channels: [] },
] as unknown as ChannelGroup[];
const ids = (l: Channel[]) => l.map((c) => c.id);

test("all channels follow the provider's numbers, those without one at the end", () => {
  assert.deepEqual(ids(allChannels(groups)), [1, 2, 3, 4]);
});

test("zapping stays in the list the channel was chosen from", () => {
  assert.deepEqual(ids(zapList(groups, { all: true, name: "" }, 1)), [1, 2, 3, 4]);
  assert.deepEqual(ids(zapList(groups, { all: false, name: "News" }, 1)), [3, 1]);
  assert.deepEqual(ids(zapList(groups, { all: false, favorites: [2, 99, 3], name: "★" }, 3)), [2, 3]);
  // No longer a favourite, unknown or empty category: all channels.
  assert.deepEqual(ids(zapList(groups, { all: false, favorites: [2], name: "★" }, 3)), [1, 2, 3, 4]);
  assert.deepEqual(ids(zapList(groups, { all: false, name: "Empty" }, 1)), [1, 2, 3, 4]);
});

test("zapping goes round the list, and nowhere when the channel is alone", () => {
  const l = allChannels(groups);
  assert.equal(neighbour(l, 1, 1)?.id, 2);
  assert.equal(neighbour(l, 1, -1)?.id, 4);
  assert.equal(neighbour(l, 4, 1)?.id, 1);
  assert.equal(neighbour([ch(1)], 1, 1), undefined);
});

test("address of a channel and of a replayed programme", () => {
  assert.equal(streamPath(5, null), "/api/live/5/stream");
  assert.equal(streamPath(5, null, "hevc=0"), "/api/live/5/stream?hevc=0");
  assert.equal(streamPath(5, { start: 100, from: 160 }), "/api/live/5/replay?start=100&from=160");
  assert.equal(streamPath(5, { start: 100, from: 160 }, "direct=1"), "/api/live/5/replay?start=100&from=160&direct=1");
});

test("a replay moves inside its programme", () => {
  const r = { start: 1000, from: 1000 };
  assert.deepEqual(moveReplay(r, 30.4, 60, 5000), { start: 1000, from: 1090 });
  assert.deepEqual(moveReplay(r, 30, -60, 5000), { start: 1000, from: 1000 });
  assert.deepEqual(moveReplay(r, 3950, 60, 5000), { start: 1000, from: 4940 });
});

test("elapsed part of a programme", () => {
  assert.equal(elapsed(100, 200, 150), 0.5);
  assert.equal(elapsed(100, 200, 50), 0);
  assert.equal(elapsed(100, 200, 500), 1);
  assert.equal(elapsed(0, 0, 50), 0);
});

test("OK and ← → belong to the selected button", () => {
  for (const [key, free, onButton] of [
    ["ArrowUp", "previous", "previous"],
    ["PageDown", "previous", "previous"],
    ["ArrowDown", "next", "next"],
    ["PageUp", "next", "next"],
    ["Enter", "ok", "show"],
    [" ", "ok", "show"],
    ["ArrowLeft", "back", undefined],
    ["ArrowRight", "forward", undefined],
    ["k", "pause", "pause"],
    ["Escape", "exit", "exit"],
    ["a", undefined, undefined],
  ] as const) {
    assert.equal(liveKey(key, false), free, key);
    assert.equal(liveKey(key, true), onButton, key);
  }
});
