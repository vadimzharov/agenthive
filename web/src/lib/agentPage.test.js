import { test } from "node:test";
import assert from "node:assert/strict";
import { shouldShowRestartAfterSave } from "./agentPage.js";

test("shows restart dialog when restartPending is true and mode is not task", () => {
  assert.strictEqual(shouldShowRestartAfterSave({ restartPending: true, spec: { mode: "persistent" } }), true);
});

test("does not show restart dialog for task mode even with restartPending", () => {
  assert.strictEqual(shouldShowRestartAfterSave({ restartPending: true, spec: { mode: "task" } }), false);
});

test("does not show restart dialog when restartPending is false", () => {
  assert.strictEqual(shouldShowRestartAfterSave({ restartPending: false, spec: { mode: "persistent" } }), false);
});

test("does not show restart dialog when restartPending is undefined", () => {
  assert.strictEqual(shouldShowRestartAfterSave({ spec: { mode: "persistent" } }), false);
});

test("does not show restart dialog when updated is null", () => {
  assert.strictEqual(shouldShowRestartAfterSave(null), false);
});

test("does not show restart dialog when updated is undefined", () => {
  assert.strictEqual(shouldShowRestartAfterSave(undefined), false);
});

test("does not show restart dialog when spec is missing", () => {
  assert.strictEqual(shouldShowRestartAfterSave({ restartPending: true }), false);
});
