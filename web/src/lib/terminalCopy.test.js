import test from "node:test";
import assert from "node:assert/strict";
import { releaseEdge, terminalClipboardAction, TERMINAL_COPY_LIMIT } from "./terminalCopy.js";

test("release edge follows the iframe's vertical bounds", () => {
  const rect = { top: 20, bottom: 220 };
  assert.equal(releaseEdge(rect, 19), "top");
  assert.equal(releaseEdge(rect, 100), "inside");
  assert.equal(releaseEdge(rect, 221), "bottom");
});

test("oversized selection directs the caller to pane history", () => {
  assert.equal(terminalClipboardAction("x".repeat(TERMINAL_COPY_LIMIT)), "copy");
  assert.equal(terminalClipboardAction("x".repeat(TERMINAL_COPY_LIMIT + 1)), "history");
  assert.equal(terminalClipboardAction("é".repeat(TERMINAL_COPY_LIMIT / 2)), "copy");
  assert.equal(terminalClipboardAction("é".repeat(TERMINAL_COPY_LIMIT / 2 + 1)), "history");
});
