import assert from "node:assert/strict";
import test from "node:test";
import { diffLines } from "./diff.js";

test("identical lines produce all-equal diff", () => {
  const lines = ["a", "b", "c"];
  const diff = diffLines(lines, lines);
  assert.deepStrictEqual(diff.map((d) => d.type), ["equal", "equal", "equal"]);
  assert.deepStrictEqual(diff.map((d) => d.value), lines);
});

test("simple insertions and deletions", () => {
  const diff = diffLines(["a", "b", "c"], ["a", "x", "c"]);
  const types = diff.map((d) => d.type);
  const values = diff.map((d) => d.value);
  assert.ok(types.includes("equal") && types.includes("removed") && types.includes("added"));
  assert.ok(values.includes("b"));
  assert.ok(values.includes("x"));
});

test("empty vs non-empty", () => {
  const d1 = diffLines([], ["a"]);
  assert.strictEqual(d1[0].type, "added");
  assert.strictEqual(d1[0].value, "a");

  const d2 = diffLines(["a"], []);
  assert.strictEqual(d2[0].type, "removed");
  assert.strictEqual(d2[0].value, "a");
});

test("completely different lines", () => {
  const diff = diffLines(["a", "b"], ["x", "y"]);
  const types = diff.map((d) => d.type);
  assert.ok(!types.includes("equal"));
});
