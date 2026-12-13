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
