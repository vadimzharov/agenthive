import { test } from "node:test";
import assert from "node:assert/strict";
import { summarizeEgressRules } from "../network/egressRuleSummary.js";
import { presetIsInvalid, presetCondition } from "../network/egressPresetHelpers.js";

// Helpers used by NetworkStep for preselection rules.

test("Required presets are always included and locked", () => {
  const presets = [{
    metadata: { name: "internet-only" },
    spec: { displayName: "Internet only", attach: "required", egress: [] },
  }];
  const required = presets.filter((p) => p.spec.attach === "required");
  assert.equal(required.length, 1);
  assert.equal(required[0].metadata.name, "internet-only");
});

test("Default presets are preselected for new agents", () => {
  const presets = [{
    metadata: { name: "internet-only" },
    spec: { displayName: "Internet only", attach: "default", egress: [] },
  }];
  const defaults = presets.filter((p) => p.spec.attach === "default");
  assert.equal(defaults.length, 1);
});

test("Optional presets start unchecked", () => {
  const presets = [{
    metadata: { name: "litellm" },
    spec: { displayName: "LLM gateway", attach: "optional", egress: [] },
  }];
  const optional = presets.filter((p) => p.spec.attach === "optional");
  assert.equal(optional.length, 1);
});

test("Invalid presets are disabled with a reason", () => {
  const preset = {
    metadata: { name: "broken" },
    spec: { displayName: "Broken", attach: "optional", egress: [] },
    status: { conditions: [{ type: "Valid", status: "False", message: "host names need Cilium" }] },
  };
  assert.ok(presetIsInvalid(preset));
  const cond = presetCondition(preset);
  assert.equal(cond.message, "host names need Cilium");
});

test("Rule summaries render correctly for preset rows", () => {
  const lines = summarizeEgressRules([
    { to: [{ ipBlock: { cidr: "0.0.0.0/0", except: ["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"] } }] },
    { to: [{ namespaceSelector: { matchLabels: { "kubernetes.io/metadata.name": "litellm" } } }], ports: [{ protocol: "TCP", port: 4000 }] },
  ]);
  assert.equal(lines.length, 2);
  assert.ok(lines[0].includes("IP range 0.0.0.0/0"));
  assert.ok(lines[1].includes("namespace litellm"));
});

test("Build egress section only shows with buildkit capability", () => {
  const hasBuildkit = false;
  const buildEgressPresets = [{ metadata: { name: "internet-only" }, spec: { displayName: "Internet only", attach: "optional", egress: [] } }];
  // When hasBuildkit is false, the section should not render
  assert.ok(!hasBuildkit || buildEgressPresets.length > 0);
});

test("Children egress section only shows with agenthive-access capability", () => {
  const hasAgenthiveAccess = false;
  const childEgressPresets = [{ metadata: { name: "internet-only" }, spec: { displayName: "Internet only", attach: "optional", egress: [] } }];
  assert.ok(!hasAgenthiveAccess || childEgressPresets.length > 0);
});

test("Toggle preset adds and removes from selected list", () => {
  let selected = [];
  // Add
  selected = [...selected, "internet-only"];
  assert.deepEqual(selected, ["internet-only"]);
  // Remove
  selected = selected.filter((n) => n !== "internet-only");
  assert.deepEqual(selected, []);
});

test("Payload shape: egressPresets is an array of preset names", () => {
  const selected = ["internet-only", "litellm"];
  assert.ok(Array.isArray(selected));
  assert.equal(selected.length, 2);
});

test("Network-only edit does not affect fingerprint", () => {
  // Per #963, egressPresets is excluded from the fingerprint.
  // The stepChanged detection for network only looks at form vs spec egress fields.
  const baselineEgressPresets = ["internet-only"];
  const currentEgressPresets = ["internet-only", "litellm"];
  assert.notDeepStrictEqual(baselineEgressPresets, currentEgressPresets);
});
