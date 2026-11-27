import assert from "node:assert/strict";
import test from "node:test";
import { rerunPayload } from "./rerun.js";

test("rerunPayload omits unchanged instructions", () => {
  assert.deepEqual(rerunPayload("run task", "run task"), {});
});

test("rerunPayload sends changed instructions", () => {
  assert.deepEqual(rerunPayload("run task", "updated task"), { taskInstructions: "updated task" });
});
