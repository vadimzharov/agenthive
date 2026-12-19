import test from "node:test";
import assert from "node:assert/strict";
import { splitStreamChunks } from "./api.js";

test("splitStreamChunks: single complete line", () => {
  const { complete, remainder } = splitStreamChunks("hello\n");
  assert.deepEqual(complete, ["hello"]);
  assert.equal(remainder, "");
});

test("splitStreamChunks: multiple complete lines", () => {
  const { complete, remainder } = splitStreamChunks("line1\nline2\nline3\n");
  assert.deepEqual(complete, ["line1", "line2", "line3"]);
  assert.equal(remainder, "");
});

test("splitStreamChunks: mid-line split", () => {
  const { complete, remainder } = splitStreamChunks("line1\npartial");
  assert.deepEqual(complete, ["line1"]);
  assert.equal(remainder, "partial");
});

test("splitStreamChunks: CRLF normalization", () => {
  const { complete, remainder } = splitStreamChunks("line1\r\nline2\r\n");
  assert.deepEqual(complete, ["line1", "line2"]);
  assert.equal(remainder, "");
});

test("splitStreamChunks: CRLF with remainder", () => {
  const { complete, remainder } = splitStreamChunks("line1\r\npartial");
  assert.deepEqual(complete, ["line1"]);
  assert.equal(remainder, "partial");
});

test("splitStreamChunks: empty chunk", () => {
  const { complete, remainder } = splitStreamChunks("");
  assert.deepEqual(complete, []);
  assert.equal(remainder, "");
});

test("splitStreamChunks: only remainder, no newline", () => {
  const { complete, remainder } = splitStreamChunks("no newline here");
  assert.deepEqual(complete, []);
  assert.equal(remainder, "no newline here");
});

test("splitStreamChunks: joined output equals original for complete lines", () => {
  const original = "first\nsecond\nthird\n";
  const { complete, remainder } = splitStreamChunks(original);
  assert.equal(complete.join("\n") + "\n" + remainder, original);
});

test("splitStreamChunks: joined output equals original with remainder", () => {
  const original = "first\nsecond\npartial";
  const { complete, remainder } = splitStreamChunks(original);
  assert.equal(complete.join("\n") + "\n" + remainder, original);
});

test("splitStreamChunks: empty lines in the middle", () => {
  const { complete, remainder } = splitStreamChunks("a\n\nb\n");
  assert.deepEqual(complete, ["a", "", "b"]);
  assert.equal(remainder, "");
});

test("splitStreamChunks: lone LF", () => {
  const { complete, remainder } = splitStreamChunks("\n");
  assert.deepEqual(complete, [""]);
  assert.equal(remainder, "");
});

test("splitStreamChunks: multiple consecutive newlines", () => {
  const { complete, remainder } = splitStreamChunks("\n\n\n");
  assert.deepEqual(complete, ["", "", ""]);
  assert.equal(remainder, "");
});
