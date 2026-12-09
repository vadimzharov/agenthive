import test from "node:test";
import assert from "node:assert/strict";
import { canContinueTask } from "./taskActions.js";

const finished = { status: "Succeeded", continuable: true };
const definition = { canContinue: true };

test("continuation requires a finished task, captured session, and supporting definition", () => {
  assert.equal(canContinueTask(finished, definition), true);
  assert.equal(canContinueTask({ ...finished, status: "Running" }, definition), false);
  assert.equal(canContinueTask({ ...finished, continuable: false }, definition), false);
  assert.equal(canContinueTask(finished, { canContinue: false }), false);
  assert.equal(canContinueTask({ ...finished, status: "Cancelled" }, definition), false);
});
