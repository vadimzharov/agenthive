import test from "node:test";
import assert from "node:assert/strict";
import { writeClipboard } from "./terminalClipboard.js";

function fakeWindow({ writeText, execResult = true }) {
  const active = { focus() {} };
  const textarea = { style: {}, setAttribute() {}, select() {}, remove() {} };
  return {
    navigator: { clipboard: { writeText } },
    document: {
      activeElement: active,
      createElement: () => textarea,
      body: { appendChild() {} },
      execCommand: () => execResult,
    },
  };
}

test("writeClipboard reports Clipboard API success", async () => {
  assert.equal(await writeClipboard(fakeWindow({ writeText: async () => {} }), "text"), true);
});

test("writeClipboard reports fallback success or failure after API rejection", async () => {
  const rejected = () => Promise.reject(new Error("denied"));
  assert.equal(await writeClipboard(fakeWindow({ writeText: rejected, execResult: true }), "text"), true);
  assert.equal(await writeClipboard(fakeWindow({ writeText: rejected, execResult: false }), "text"), false);
});
