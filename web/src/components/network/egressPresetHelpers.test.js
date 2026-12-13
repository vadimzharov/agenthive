import { test } from "node:test";
import assert from "node:assert/strict";
import { presetCondition, presetIsInvalid, presetRuleSummaries } from "./egressPresetHelpers.js";

test("preset helpers identify invalid condition and format rules", () => {
  const preset = { spec: { egress: [{ to: [{ ipBlock: { cidr: "192.0.2.0/24" } }] }] }, status: { conditions: [{ type: "Valid", status: "False", message: "unsupported rule" }] } };
  assert.equal(presetIsInvalid(preset), true);
  assert.equal(presetCondition(preset).message, "unsupported rule");
  assert.match(presetRuleSummaries(preset)[0], /192.0.2.0\/24/);
  assert.equal(presetIsInvalid({}), false);
});

test("presetUsers reads usedBy and marks Required presets", async () => {
  const { presetUsers } = await import("./egressPresetHelpers.js");
  assert.deepEqual(presetUsers({ spec: { attach: "required" } }), ["every agent (required)"]);
  assert.deepEqual(presetUsers({ spec: { attach: "optional" }, usedBy: ["planner"], usedByBuildEgress: ["x", "y"], usedBySettings: ["fleet default build egress"] }), ["planner", "build egress of 2 agents", "fleet default build egress"]);
  assert.deepEqual(presetUsers({ spec: { attach: "optional" } }), []);
});
