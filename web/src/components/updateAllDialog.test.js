import test from "node:test";
import assert from "node:assert/strict";
import { updateAllDialogView } from "./updateAllDialog.js";

test("update all dialog starts in confirm mode and resets when reopened", () => {
  assert.deepEqual(updateAllDialogView(null), {
    mode: "confirm",
    title: "Update all outdated agents?",
  });
  assert.equal(updateAllDialogView({ updated: 1 }).mode, "results");
  assert.equal(updateAllDialogView(null).mode, "confirm");
});

test("successful update results show counts and the success title", () => {
  assert.deepEqual(updateAllDialogView({ updated: 2, skipped: 1, errors: 0 }), {
    mode: "results",
    title: "Agents updated",
    summary: "2 updated · 1 skipped · 0 failed",
  });
});

test("partial failures and thrown request errors use the error title", () => {
  assert.equal(updateAllDialogView({ updated: 1, skipped: 0, errors: 1 }).title, "Update finished with errors");
  assert.deepEqual(updateAllDialogView({ updated: 0, skipped: 0, errors: 1 }), {
    mode: "results",
    title: "Update finished with errors",
    summary: "0 updated · 0 skipped · 1 failed",
  });
});
