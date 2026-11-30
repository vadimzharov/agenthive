import test from "node:test";
import assert from "node:assert/strict";
import { gatewayCredentialKey } from "./gatewayKey.js";

test("gateway credential names match each agent type", () => {
  assert.equal(gatewayCredentialKey("opencode"), "LLM_API_KEY");
  assert.equal(gatewayCredentialKey("claude"), "ANTHROPIC_API_KEY");
  assert.equal(gatewayCredentialKey("codex"), "LLM_API_KEY");
});
