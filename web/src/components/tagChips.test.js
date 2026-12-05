import test from "node:test";
import assert from "node:assert/strict";
import { visibleTagChips } from "./tagChips.js";

test("tag chips use only user tags and summarize tags past the limit", () => {
  const { visible, hidden } = visibleTagChips(["team:payments", "experimental", "region:west"], 2);
  assert.deepEqual(visible, ["team:payments", "experimental"]);
  assert.deepEqual(hidden, ["region:west"]);
});

test("tag chips handle an absent tag list", () => {
  assert.deepEqual(visibleTagChips(undefined, 2), { visible: [], hidden: [] });
});
