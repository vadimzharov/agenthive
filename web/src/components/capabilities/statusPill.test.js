import assert from "node:assert/strict";
import test from "node:test";
import { statusPillInfo } from "./statusPill.js";

test("statusPillInfo: invalid takes priority", () => {
  const pill = statusPillInfo({ valid: false, modified: true, newerBuiltInAvailable: true }, true, 3);
  assert.strictEqual(pill.label, "Invalid");
  assert.ok(pill.className.includes("destructive"));
});

test("statusPillInfo: newer built-in when modified and newer", () => {
  const pill = statusPillInfo({ valid: true, modified: true, newerBuiltInAvailable: true }, true, 2);
  assert.strictEqual(pill.label, "Newer built-in available");
  assert.ok(pill.className.includes("amber"));
});

test("statusPillInfo: edited when modified but not newer", () => {
  const pill = statusPillInfo({ valid: true, modified: true, newerBuiltInAvailable: false }, true, 1);
  assert.strictEqual(pill.label, "Edited");
  assert.ok(pill.className.includes("sky"));
});

test("statusPillInfo: not in use when count is 0 and no def status", () => {
  const pill = statusPillInfo(null, false, 0);
  assert.strictEqual(pill.label, "Not in use");
  assert.ok(pill.className.includes("muted"));
});

test("statusPillInfo: valid when unmodified extension with usage", () => {
  const pill = statusPillInfo({ valid: true, modified: false, newerBuiltInAvailable: false }, true, 5);
  assert.strictEqual(pill.label, "Valid");
  assert.ok(pill.className.includes("emerald"));
});

test("statusPillInfo: valid when no definitionStatus and in use", () => {
  const pill = statusPillInfo(undefined, true, 2);
  assert.strictEqual(pill.label, "Valid");
  assert.ok(pill.className.includes("emerald"));
});

test("statusPillInfo: invalid overrides not in use", () => {
  const pill = statusPillInfo({ valid: false, modified: false, newerBuiltInAvailable: false }, false, 0);
  assert.strictEqual(pill.label, "Invalid");
});

test("statusPillInfo: newer built-in overrides not in use", () => {
  const pill = statusPillInfo({ valid: true, modified: true, newerBuiltInAvailable: true }, false, 0);
  assert.strictEqual(pill.label, "Newer built-in available");
});

test("statusPillInfo: core skill newer built-in marker", () => {
  const pill = statusPillInfo({ edited: true, newerBuiltInAvailable: true }, true, 1);
  assert.strictEqual(pill.label, "Newer built-in available");
  assert.ok(pill.className.includes("amber"));
});

test("statusPillInfo: edited core skill marker", () => {
  const pill = statusPillInfo({ edited: true, newerBuiltInAvailable: false }, true, 1);
  assert.strictEqual(pill.label, "Edited");
  assert.ok(pill.className.includes("sky"));
});

for (const [inUse, count] of [[false, 0], [true, 2]]) {
  test(`statusPillInfo: unedited core skill preserves default status (inUse=${inUse})`, () => {
    const core = statusPillInfo({ edited: false, newerBuiltInAvailable: false }, inUse, count);
    assert.deepStrictEqual(core, statusPillInfo(null, inUse, count));
  });
}
