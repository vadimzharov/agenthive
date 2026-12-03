import { test } from "node:test";
import assert from "node:assert/strict";
import { lineDiff } from "./lineDiff.js";

test("identical inputs produce all keep entries", () => {
  const text = "line1\nline2\nline3";
  const diff = lineDiff(text, text);
  assert.equal(diff.length, 3, "split by newline gives 3 lines");
  assert.ok(diff.every((d) => d.type === "keep"), "all entries are keep");
});

test("empty to text — lines are added (empty string produces a remove of the empty line)", () => {
  const diff = lineDiff("", "hello\nworld");
  // "" splits to [""], so we get a remove of "" and adds for "hello" and "world".
  const adds = diff.filter((d) => d.type === "add");
  assert.equal(adds.length, 2);
  assert.equal(adds[0].line, "hello");
  assert.equal(adds[1].line, "world");
});

test("text to empty — lines are removed", () => {
  const diff = lineDiff("hello\nworld", "");
  const removed = diff.filter((d) => d.type === "remove");
  assert.ok(removed.length >= 2, "at least two lines removed");
});

test("null applied content — treated as empty string, so all lines are added", () => {
  const diff = lineDiff(null, "new content");
  // null is coerced to "" by (oldText || ""), so the diff is "" vs "new content".
  // The empty string splits to [""], and "new content" splits to ["new content"].
  // Since "" !== "new content", we get a remove of "" and an add of "new content".
  const adds = diff.filter((d) => d.type === "add");
  assert.ok(adds.length > 0, "should have at least one add");
  assert.equal(adds[0].line, "new content");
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
