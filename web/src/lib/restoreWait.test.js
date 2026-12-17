import test from "node:test";
import assert from "node:assert/strict";
import { advanceRestoreWait, RESTORE_WAIT_TIMEOUT_MS } from "./restoreWait.js";

test("restore wait requires a failed response before a successful response", () => {
  assert.deepEqual(advanceRestoreWait({ seenDown: false }, true), { seenDown: false, ready: false });
  assert.deepEqual(advanceRestoreWait({ seenDown: false }, false), { seenDown: true, ready: false });
  assert.deepEqual(advanceRestoreWait({ seenDown: true }, true), { seenDown: true, ready: true });
});

test("restore wait has a three minute timeout", () => {
  assert.equal(RESTORE_WAIT_TIMEOUT_MS, 180_000);
});
