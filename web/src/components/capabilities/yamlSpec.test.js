import assert from "node:assert/strict";
import test from "node:test";
import { specToYaml, yamlToSpec, validateYaml } from "./yamlSpec.js";

const sampleSpec = {
  displayName: "Code Server",
  shortName: "ide",
  category: "Dev tools",
  hiveLabel: "IDE",
  summary: "A code-server IDE sidecar",
  compatibility: { agentTypes: ["*"], modes: ["persistent"] },
  requires: { toolbox: false, adminOnly: false },
  settings: [{ key: "ide", type: "surface", label: "IDE web UI", password: true }],
  fleetSettings: [],
  skill: { name: "ide", content: "---\nname: ide\n---\n" },
};

test("spec YAML round-trips without changing nested values", () => {
  const yaml = specToYaml(sampleSpec);
  const { spec, error } = yamlToSpec(yaml);
  assert.equal(error, null);
  assert.deepEqual(spec, sampleSpec);
});

test("full AgentCapability YAML extracts the spec", () => {
  const yaml = `apiVersion: agenthive.io/v1alpha1\nkind: AgentCapability\nmetadata:\n  name: code-server\nspec:\n${specToYaml(sampleSpec).split("\n").map((line) => `  ${line}`).join("\n")}`;
  assert.deepEqual(yamlToSpec(yaml).spec, sampleSpec);
});

test("YAML syntax errors include source position", () => {
  const error = validateYaml("displayName: [broken\n");
  assert.ok(error);
  assert.equal(typeof error.message, "string");
  assert.ok(error.line != null);
});

test("empty YAML parses as an empty spec", () => {
  assert.deepEqual(yamlToSpec("\n"), { spec: null, error: null });
});
