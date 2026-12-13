import test from "node:test";
import assert from "node:assert/strict";
import { customiseTemplate } from "./templateCustomise.js";

test("customising carries open values over fixed values without duplicates", () => {
  const template = {
    instance: { agentType: "opencode", envCredentialIds: ["shared"], envCredentialNames: ["Shared"], capabilities: { buildkit: { registryCredentialIds: ["fixed-registry"] } } },
    parameters: [{ field: "credentials", needs: [
      { id: "model", kind: "env" }, { id: "git", kind: "env" }, { id: "push", kind: "registry" },
    ] }],
  };
  const credentials = [{ id: "shared", name: "Shared", kind: "env" }, { id: "registry", name: "Registry", kind: "registry" }];
  const result = customiseTemplate(template, { credentials: { model: "shared", git: "shared", push: "registry" }, llmGateway: "Gateway" }, credentials, [{ name: "Gateway", baseUrl: "https://gateway.example/v1", models: ["model"] }]);
  assert.deepEqual(result.overrides.envCredentialIds, ["shared"]);
  assert.deepEqual(result.overrides.envCredentialNames, ["Shared"]);
  assert.deepEqual(result.registryCredentialIds, ["fixed-registry", "registry"]);
  assert.equal(result.overrides.llmSetDefault, true);
  assert.equal(result.overrides.llmModels, "model");
});
