import test from "node:test";
import assert from "node:assert/strict";
import { templateAccessLabel, templateOwnerLabel, templateParametersLabel } from "./templateLabels.js";

test("built-in labels show AgentHive ownership and Everyone access", () => {
  const template = { builtIn: true, owner: "agenthive:builtin", shared: false };
  assert.equal(templateOwnerLabel(template), "AgentHive");
  assert.equal(templateAccessLabel(template), "Everyone");
});

test("open fields use readable credential and gateway names", () => {
  assert.equal(templateParametersLabel([{ field: "credentials" }, { field: "llmGateway" }, { field: "taskInstructions", required: true }]), "Credentials, LLM gateway, Task instructions *");
});
