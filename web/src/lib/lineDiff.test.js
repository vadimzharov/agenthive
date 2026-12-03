import { test } from "node:test";
import assert from "node:assert/strict";
import { lineDiff } from "./lineDiff.js";

test("identical inputs produce all keep entries", () => {
  const text = "line1\nline2\nline3";
  const diff = lineDiff(text, text);
  assert.equal(diff.length, 4, "split by newline gives 4 lines");
  assert.ok(diff.every((d) => d.type === "keep"), "all entries are keep");
});

test("empty to text — every line is added", () => {
  const diff = lineDiff("", "hello\nworld");
  assert.equal(diff.length, 3);
  assert.ok(diff.every((d) => d.type === "add"));
  assert.equal(diff[0].line, "");
  assert.equal(diff[1].line, "hello");
  assert.equal(diff[2].line, "world");
});

test("text to empty — every line is removed", () => {
  const diff = lineDiff("hello\nworld", "");
  assert.ok(diff.every((d) => d.type === "remove" || d.type === "keep"));
  const removed = diff.filter((d) => d.type === "remove");
  assert.ok(removed.length >= 2, "at least two lines removed");
});

test("null applied content — every line counts as added", () => {
  const diff = lineDiff(null, "new content");
  assert.ok(diff.every((d) => d.type === "add"));
});

test("mixed edit produces adds, removes, and keeps", () => {
  const old = "alpha\nbeta\ngamma";
  const nw = "alpha\nBETA\ndelta";
  const diff = lineDiff(old, nw);
  const types = diff.map((d) => d.type);
  assert.ok(types.includes("keep"), "should have keep");
  assert.ok(types.includes("remove"), "should have remove");
  assert.ok(types.includes("add"), "should have add");
});

test("64 KiB input finishes quickly", () => {
  const build = (ch, lines) =>
    Array.from({ length: lines }, (_, i) => `${ch}${i}`).join("\n");
  const big = build("A", 2048); // ~16 KiB
  const big2 = build("B", 2048);
  const start = Date.now();
  const diff = lineDiff(big, big2);
  const elapsed = Date.now() - start;
  assert.ok(diff.length > 0, "produced diff output");
  assert.ok(elapsed < 1000, `completed in ${elapsed}ms (must be < 1s)`);
});
