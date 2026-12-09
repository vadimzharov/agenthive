import test from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { GatewayCredentialHint } from "./GatewayCredentialHint.js";
import { setAgentDefinitionsForTests } from "../../lib/agentDefinitions.js";

setAgentDefinitionsForTests([
  { agentType: "opencode", llm: { keyEnv: "LLM_API_KEY" } },
  { agentType: "claude", llm: { keyEnv: "ANTHROPIC_API_KEY" } },
  { agentType: "codex", llm: { keyEnv: "LLM_API_KEY" } },
]);

test("rendered gateway guidance names the credential expected by each agent", () => {
  for (const [agentType, key] of [["opencode", "LLM_API_KEY"], ["claude", "ANTHROPIC_API_KEY"], ["codex", "LLM_API_KEY"]]) {
    const markup = renderToStaticMarkup(React.createElement(GatewayCredentialHint, { agentType }));
    assert.match(markup, new RegExp(`>${key}<`));
    assert.match(markup, /in Credentials/);
  }
});
