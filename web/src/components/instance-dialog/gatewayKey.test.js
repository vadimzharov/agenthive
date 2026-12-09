import test from "node:test";
import assert from "node:assert/strict";
import { gatewayCredentialKey } from "./gatewayKey.js";
import { setAgentDefinitionsForTests } from "../../lib/agentDefinitions.js";

setAgentDefinitionsForTests([
  { agentType: "opencode", llm: { keyEnv: "LLM_API_KEY" } },
  { agentType: "claude", llm: { keyEnv: "ANTHROPIC_API_KEY" } },
  { agentType: "codex", llm: { keyEnv: "LLM_API_KEY" } },
]);

test("gateway credential names match each agent type", () => {
  assert.equal(gatewayCredentialKey("opencode"), "LLM_API_KEY");
  assert.equal(gatewayCredentialKey("claude"), "ANTHROPIC_API_KEY");
  assert.equal(gatewayCredentialKey("codex"), "LLM_API_KEY");
});
