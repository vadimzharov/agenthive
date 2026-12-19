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

// streamTaskLogs end to end: chunks that split lines in the middle and at
// line ends must join (as TasksTab.jsx appends them) into the original text.
test("streamTaskLogs: appended chunks reproduce the log", async () => {
  const { api } = await import("./api.js");
  const parts = ["> Bash: one\n> Ba", "sh: two\n", "Error: Exit code 5", "\n> Bash: three\r", "\npartial tail"];
  const enc = new TextEncoder();
  const realFetch = globalThis.fetch;
  let calls = 0;
  globalThis.fetch = async () => {
    calls++;
    const body = new ReadableStream({
      start(c) { for (const p of parts) c.enqueue(enc.encode(p)); c.close(); },
    });
    return new Response(body, { status: 200 });
  };
  const controller = new AbortController();
  let text = "";
  try {
    for await (const chunk of api.streamTaskLogs("i1", "t1", { signal: controller.signal })) {
      text = chunk.replace ? chunk.lines : text + chunk.lines;
      if (text.endsWith("partial tail")) { controller.abort(); break; }
    }
  } finally {
    globalThis.fetch = realFetch;
  }
  assert.equal(calls, 1);
  assert.equal(text, "> Bash: one\n> Bash: two\nError: Exit code 5\n> Bash: three\npartial tail");
});
