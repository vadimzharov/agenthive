import test from "node:test";
import assert from "node:assert/strict";
import { hubTagsLine } from "./hiveTags.js";

test("hub tooltip lists user tags on one line", () => {
  assert.equal(hubTagsLine(["team:docs", "experimental"]), "Tags: team:docs, experimental");
});

test("hub tooltip omits an empty tag line", () => {
  assert.equal(hubTagsLine([]), "");
});
