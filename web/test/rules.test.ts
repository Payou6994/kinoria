// Rules of the interface that need no browser: node --test (npm test).
import assert from "node:assert/strict";
import { test } from "node:test";
import { homeKey } from "../src/homecache.ts";
import { retryPosition } from "../src/retry.ts";
import { erasesText } from "../src/textfield.ts";

test("Backspace erases in a text field, and goes back elsewhere", () => {
  for (const type of ["text", "search", "password", "url", "number", ""]) assert.equal(erasesText({ tagName: "INPUT", type }), true, type);
  for (const type of ["checkbox", "radio", "range", "file"]) assert.equal(erasesText({ tagName: "INPUT", type }), false, type);
  assert.equal(erasesText({ tagName: "INPUT", type: "text", readOnly: true }), false);
  assert.equal(erasesText({ tagName: "BUTTON", type: "submit" }), false);
});

test("a kept home page is never shown to another profile, account or language", () => {
  const adult = { user: 1, profile: 1, lang: "fr" };
  const key = homeKey(adult);
  assert.equal(homeKey({ ...adult }), key);
  assert.notEqual(homeKey({ ...adult, profile: 2 }), key);
  assert.notEqual(homeKey({ ...adult, user: 2 }), key);
  assert.notEqual(homeKey({ ...adult, lang: "en" }), key);
  assert.notEqual(homeKey({ ...adult, kind: "movie" }), key);
});

test("« Réessayer » starts again where the apps' player stopped", () => {
  assert.equal(retryPosition(0, 4800), 4800);
  assert.equal(retryPosition(600, 1200.5), 1200.5);
  assert.equal(retryPosition(600, 0), 600);
  assert.equal(retryPosition(600, undefined), 600);
  assert.equal(retryPosition(600, NaN), 600);
});
