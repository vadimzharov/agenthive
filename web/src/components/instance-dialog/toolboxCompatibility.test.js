import test from "node:test";
import assert from "node:assert/strict";
import { missingToolReason, missingToolSummary } from "./toolboxCompatibility.js";

test("toolbox compatibility reports missing required commands", () => {
  assert.equal(missingToolReason({ requires: { tools: ["kubectl", "helm"] } }, { name: "Minimal", tools: ["git"] }), "Needs kubectl, helm; the Minimal toolbox image does not include them");
});

test("undeclared tool lists keep custom toolbox entries compatible", () => {
  assert.equal(missingToolReason({ requires: { tools: ["buildctl"] } }, { name: "Custom" }), "");
});

test("capabilities without tool requirements are compatible", () => {
  assert.equal(missingToolReason({ requires: { toolbox: true } }, { name: "Minimal", tools: ["git"] }), "");
});

test("selected capability and toolbox catalog shapes produce the helper missing-tools value", () => {
  const catalog = [{ id: "kubernetes", tier: "core", source: "builtin", displayName: "Kubernetes", requires: { tools: ["kubectl", "helm"] } }];
  const selected = { kubernetes: { enabled: true } };
  const image = { name: "Minimal", repository: "example.invalid/tools", tag: "1", tools: ["git"] };
  assert.match(missingToolSummary(selected, catalog, image), /Kubernetes: Needs kubectl, helm/);
});
