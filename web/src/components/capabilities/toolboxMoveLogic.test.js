import test from "node:test";
import assert from "node:assert/strict";
import { toolboxMoveSummary } from "./toolboxMoveLogic.js";

test("move summary counts updated, skipped and failed agents", () => {
  assert.equal(toolboxMoveSummary([
    { updated: true }, { updated: true }, { skipped: true }, { error: "failed" },
  ]), "2 moved, 1 skipped, 1 failed");
});

test("empty move summary is explicit", () => {
  assert.equal(toolboxMoveSummary([]), "0 moved, 0 skipped, 0 failed");
});
