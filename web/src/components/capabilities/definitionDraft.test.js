import test from "node:test";
import assert from "node:assert/strict";
import { parseSectionText, sectionText, setSection } from "./definitionDraft.js";

test("an array section round-trips as an array", () => {
  const settings = [{ key: "image", type: "string" }, { key: "size", type: "string" }];
  const { value, error } = parseSectionText(sectionText(settings));
  assert.equal(error, null);
  assert.ok(Array.isArray(value));
  assert.deepEqual(value, settings);
  const draft = setSection({ settings: [] }, "settings", value);
  assert.ok(Array.isArray(draft.settings));
});

test("invalid JSON is reported and never becomes a value", () => {
  const { value, error } = parseSectionText('[{"key": "image"');
  assert.equal(value, undefined);
  assert.ok(error);
});

test("empty text removes the section", () => {
  assert.deepEqual(parseSectionText("   "), { value: undefined, error: null });
  assert.deepEqual(setSection({ chart: { oci: "builtin://registry" }, displayName: "x" }, "chart", undefined), { displayName: "x" });
});

test("an absent section shows as empty text", () => {
  assert.equal(sectionText(undefined), "");
  assert.equal(sectionText(null), "");
});

test("setSection does not mutate the draft", () => {
  const draft = { displayName: "a" };
  const next = setSection(draft, "displayName", "b");
  assert.equal(draft.displayName, "a");
  assert.equal(next.displayName, "b");
});
