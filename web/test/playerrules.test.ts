// Rules of the player: node --test (npm test).
import assert from "node:assert/strict";
import { test } from "node:test";
import { clampPosition, endedEarly, keyAction, sliderMove, soundOutput, streamQuery } from "../src/playerrules.ts";

test("a seek stays inside the film, and is free forward while the duration is unknown", () => {
  assert.equal(clampPosition(50, 100), 50);
  assert.equal(clampPosition(-10, 100), 0);
  assert.equal(clampPosition(500, 100), 99);
  assert.equal(clampPosition(500, 0), 500);
  assert.equal(clampPosition(-10, 0), 0);
});

test("a stream cut before the end is not the end of the film", () => {
  assert.equal(endedEarly(1000, 6000), true);
  assert.equal(endedEarly(5909, 6000), true);
  assert.equal(endedEarly(5910, 6000), false);
  assert.equal(endedEarly(6000, 6000), false);
  assert.equal(endedEarly(1000, 0), false);
});

test("the sound announced by the server wins over the one deduced from the track", () => {
  assert.equal(soundOutput("copy", "5.1"), "copy");
  assert.equal(soundOutput(undefined, "5.1(side)"), "aac51");
  assert.equal(soundOutput(undefined, "7.1"), "aac51");
  for (const stereo of ["mono", "stereo", "1 channel", "1 channels", "2 channels", "", undefined]) assert.equal(soundOutput(undefined, stereo), "aac", stereo);
});

test("position, track and subtitles are only asked of a conversion", () => {
  const q = { player: "p=1", version: "hevc=0", converted: true, offset: 12.34, seekToken: "ab", audio: 2, sid: "s1" };
  assert.equal(streamQuery(q), "p=1&hevc=0&start=12.3&seek=ab&audio=2&sid=s1");
  assert.equal(streamQuery({ ...q, converted: false, seekToken: "" }), "p=1&hevc=0");
  assert.equal(streamQuery({ ...q, version: "", offset: 0, seekToken: "", audio: 0, sid: "" }), "p=1");
});

test("arrows and OK belong to the selected button, letters always to the player", () => {
  for (const [key, free, onControl] of [
    ["Enter", "toggle", "show"],
    [" ", "toggle", "show"],
    ["ArrowRight", "forward", "show"],
    ["ArrowLeft", "back", "show"],
    ["ArrowUp", "show", "show"],
    ["ArrowDown", "show", "show"],
    ["k", "toggle", "toggle"],
    ["l", "forward", "forward"],
    ["j", "back", "back"],
    ["f", "fullscreen", "fullscreen"],
    ["m", "mute", "mute"],
    ["Escape", "escape", "escape"],
    ["a", undefined, undefined],
  ] as const) {
    assert.equal(keyAction(key, false), free, key);
    assert.equal(keyAction(key, true), onControl, key);
  }
});

test("keys of the progress bar", () => {
  assert.deepEqual(sliderMove("ArrowLeft", 100), { by: -10 });
  assert.deepEqual(sliderMove("ArrowUp", 100), { by: 10 });
  assert.deepEqual(sliderMove("PageDown", 100), { by: -60 });
  assert.deepEqual(sliderMove("Home", 0), { to: 0 });
  assert.deepEqual(sliderMove("End", 100), { to: 99 });
  assert.equal(sliderMove("End", 0), undefined);
  assert.equal(sliderMove("a", 100), undefined);
});
