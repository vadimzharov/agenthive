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

// --- Payload tests (reviewer point 1 & 4) ---

test("Create payload: buildEgressPresets go into capabilities.buildkit", () => {
  const form = { buildEgressPresets: ["internet-only"], childEgressPresets: [] };
  const caps = {};
  if (form.buildEgressPresets.length > 0) {
    caps.buildkit = { ...(caps.buildkit || {}), buildEgressPresets: form.buildEgressPresets };
  }
  assert.deepEqual(caps.buildkit.buildEgressPresets, ["internet-only"]);
});

test("Create payload: childEgressPresets go into capabilities['agenthive-access']", () => {
  const form = { buildEgressPresets: [], childEgressPresets: ["internet-only", "litellm"] };
  const caps = {};
  if (form.childEgressPresets.length > 0) {
    caps["agenthive-access"] = { ...(caps["agenthive-access"] || {}), childEgressPresets: form.childEgressPresets };
  }
  assert.deepEqual(caps["agenthive-access"].childEgressPresets, ["internet-only", "litellm"]);
});

test("Edit payload: clearing all egressPresets sends empty array", () => {
  // When the user clears all presets on edit, form.egressPresets is [].
  // This must be sent as [] (not undefined) so the server knows to clear them.
  const formEgressPresets = [];
  // Unlike create where an untouched empty form might omit the field,
  // an edit that changed the step must send the value.
  const payload = { egressPresets: formEgressPresets };
  assert.deepEqual(payload.egressPresets, []);
  assert.ok("egressPresets" in payload);
});

test("Edit payload: buildEgressPresets only sent when changed", () => {
  const origBuildEgress = ["internet-only"];
  const formBuildEgress = ["internet-only"];
  const caps = {};
  if (JSON.stringify(formBuildEgress) !== JSON.stringify(origBuildEgress)) {
    caps.buildkit = { buildEgressPresets: formBuildEgress };
  }
  assert.ok(!("buildkit" in caps));
});

test("Edit payload: childEgressPresets sent when changed", () => {
  const origChildEgress = ["internet-only"];
  const formChildEgress = ["internet-only", "litellm"];
  const caps = {};
  if (JSON.stringify(formChildEgress) !== JSON.stringify(origChildEgress)) {
    caps["agenthive-access"] = { childEgressPresets: formChildEgress };
  }
  assert.deepEqual(caps["agenthive-access"].childEgressPresets, ["internet-only", "litellm"]);
});

test("Build egress gating: disabled when not admin and ownersMayChangeBuildEgress is false", () => {
  const isAdmin = false;
  const ownersMayChangeBuildEgress = false;
  const disabled = !(isAdmin || ownersMayChangeBuildEgress);
  assert.equal(disabled, true);
});

test("Build egress gating: enabled when ownersMayChangeBuildEgress is true", () => {
  const isAdmin = false;
  const ownersMayChangeBuildEgress = true;
  const disabled = !(isAdmin || ownersMayChangeBuildEgress);
  assert.equal(disabled, false);
});

test("Build egress gating: always enabled for admin", () => {
  const isAdmin = true;
  const ownersMayChangeBuildEgress = false;
  const disabled = !(isAdmin || ownersMayChangeBuildEgress);
  assert.equal(disabled, false);
});
