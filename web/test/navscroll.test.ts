// Scrolling to the element selected with the remote: node --test (npm test).
import assert from "node:assert/strict";
import { test } from "node:test";
import { scrollBy } from "../src/navscroll.ts";

const SCREEN = 540; // TV page: 960 × 540

test("an element in view does not move the page", () => {
  assert.equal(scrollBy({ top: 100, bottom: 150 }, SCREEN, 0), undefined);
  assert.equal(scrollBy({ top: 260, bottom: 312 }, SCREEN, 200), undefined);
});

test("an element below the screen comes up to a quarter of it", () => {
  assert.equal(scrollBy({ top: 560, bottom: 600 }, SCREEN, 0), 560 - 135);
  assert.equal(scrollBy({ top: 20, bottom: 60 }, SCREEN, 0), 20 - 135);
});

test("a line of the guide comes just under its banner, wherever the banner still is", () => {
  assert.equal(scrollBy({ top: 800, bottom: 852 }, SCREEN, 200), 800 - 212);
  assert.equal(scrollBy({ top: 150, bottom: 202 }, SCREEN, 200), 150 - 212);
});
