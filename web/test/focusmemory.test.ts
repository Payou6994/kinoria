import assert from "node:assert/strict";
import { test } from "node:test";
import { findAgain, placeOf, type Item } from "../src/focusmemory.ts";

const menu: Item[] = [{}, {}, {}];
const row = (name: string, ...keys: string[]): Item[] => keys.map((key) => ({ row: name, key }));

test("the film left in a row that loads last is waited for", () => {
  const place = placeOf([...menu, ...row("continue", "7", "8"), ...row("top", "1", "2")], 3);
  assert.equal(findAgain([...menu, ...row("top", "1", "2")], place, false), -1, "nothing else is selected meanwhile");
  assert.equal(findAgain([...menu, ...row("continue", "7", "8"), ...row("top", "1", "2")], place, false), 3);
});

test("a film that changed place in its row is followed", () => {
  const place = placeOf([...menu, ...row("continue", "7", "8", "9")], 5);
  assert.equal(findAgain([...menu, ...row("continue", "9", "7", "8")], place, false), 3);
});

test("the same film in another row is not mistaken for it", () => {
  const place = placeOf([...menu, ...row("continue", "7"), ...row("rated", "7")], 4);
  assert.equal(findAgain([...menu, ...row("continue", "7"), ...row("top", "7"), ...row("rated", "7")], place, false), 5);
});

test("a film that left its row gives its place to its neighbour, once the page is loaded", () => {
  const place = placeOf([...menu, ...row("continue", "7", "8", "9")], 4);
  const now = [...menu, ...row("continue", "7", "9")];
  assert.equal(findAgain(now, place, false), -1);
  assert.equal(findAgain(now, place, true), 4);
  const last = placeOf([...menu, ...row("continue", "7", "8")], 4);
  assert.equal(findAgain([...menu, ...row("continue", "7")], last, true), 3, "the last one of the row");
});

test("a row that is gone: nothing far away is selected", () => {
  const place = placeOf([...menu, ...row("continue", "7"), ...row("top", "1", "2")], 3);
  assert.equal(findAgain([...menu, ...row("top", "1", "2")], place, true), -1);
});

test("a button without a title is found by its rank", () => {
  const place = placeOf(menu, 2);
  assert.equal(findAgain(menu, place, false), 2);
  assert.equal(findAgain([{}], place, true), -1);
});
