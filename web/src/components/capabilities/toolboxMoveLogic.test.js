import test from "node:test";
import assert from "node:assert/strict";
import { agentCountLabel, selectedAgentImageWarnings, toolboxAgentSelectable, toolboxAgentSkipReason, toolboxMoveResultText, toolboxMoveSummary, toolboxMoveTargetState } from "./toolboxMoveLogic.js";

test("move summary counts updated, skipped and failed agents", () => {
  assert.equal(toolboxMoveSummary([
    { updated: true }, { updated: true }, { skipped: true }, { error: "failed" },
  ]), "2 moved, 1 skipped, 1 failed");
});

test("move summary reports agents left after stopping", () => {
  assert.equal(toolboxMoveSummary([{ updated: true }], 2), "1 moved, 0 skipped, 0 failed, 2 agents not moved");
});

test("empty move summary is explicit", () => {
  assert.equal(toolboxMoveSummary([]), "0 moved, 0 skipped, 0 failed");
});

test("move target defaults to the catalog default and omits the source image", () => {
  const images = [
    { name: "Old", repository: "tools", tag: "v1", isDefault: false },
    { name: "Default", repository: "tools", tag: "v2", isDefault: true },
  ];
  assert.deepEqual(toolboxMoveTargetState(images, "tools:v1"), { options: [images[1]], target: "Default" });
});

test("move target is empty when agents already use the default", () => {
  const images = [
    { name: "Default", repository: "tools", tag: "v2", isDefault: true },
    { name: "Other", repository: "tools", tag: "v3", isDefault: false },
  ];
  assert.deepEqual(toolboxMoveTargetState(images, "tools:v2"), { options: [images[1]], target: "" });
});

test("agent count labels use singular and plural correctly", () => {
  assert.equal(agentCountLabel(0), "0 agents");
  assert.equal(agentCountLabel(1), "1 agent");
  assert.equal(agentCountLabel(2), "2 agents");
});

test("move result explains stopped agents and restart failures", () => {
  assert.equal(toolboxMoveResultText({ updated: true }, { spec: { stopped: true } }), "Moved; gets the image at its next start");
  assert.equal(toolboxMoveResultText({ updated: true, error: "pod unavailable" }), "Moved, but the restart failed: pod unavailable");
});

test("task and restored-but-not-deployed agents are not selectable", () => {
  assert.equal(toolboxAgentSelectable({ spec: { mode: "task" } }), false);
  assert.equal(toolboxAgentSkipReason({ spec: { restored: "not-deployed" } }), "Restored but not deployed");
  assert.equal(toolboxAgentSkipReason({ phase: "NotDeployed", spec: {} }), "Restored but not deployed");
  assert.equal(toolboxAgentSelectable({ spec: { mode: "persistent" } }), true);
});

test("only selected agents with an image warning are returned", () => {
  const affected = { spec: { id: "a" }, agentImageChange: { warning: { code: "opencode-v1-to-v2" } } };
  const unaffected = { spec: { id: "b" } };
  assert.deepEqual(selectedAgentImageWarnings([affected, unaffected], new Set(["b"])), []);
  assert.deepEqual(selectedAgentImageWarnings([affected, unaffected], new Set(["a", "b"])), [affected]);
  assert.deepEqual(selectedAgentImageWarnings([affected], new Set()), []);
});
