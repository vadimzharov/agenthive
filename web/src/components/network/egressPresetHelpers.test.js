import { test } from "node:test";
import assert from "node:assert/strict";
import { presetCondition, presetIsInvalid, presetHasHosts, presetRuleSummaries } from "./egressPresetHelpers.js";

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

test("presetHasHosts and presetRuleSummaries include host groups", () => {
  const preset = {
    spec: {
      egress: [{ to: [{ ipBlock: { cidr: "203.0.113.0/24" } }] }],
      hosts: [{ names: ["api.github.com", "*.githubusercontent.com"], ports: [{ protocol: "TCP", port: 443 }] }],
    },
  };
  assert.equal(presetHasHosts(preset), true);
  assert.equal(presetHasHosts({ spec: {} }), false);
  const summaries = presetRuleSummaries(preset);
  assert.equal(summaries.length, 2);
  assert.ok(summaries[0].includes("203.0.113.0/24"));
  assert.ok(summaries[1].includes("host name, Cilium"));
});

test("presetIsInvalid tolerates a preset missing from the catalog", () => {
  assert.equal(presetIsInvalid(undefined), false);
});
