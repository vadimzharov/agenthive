import test from "node:test";
import assert from "node:assert/strict";
import { definitionFields, definitionFor, compatibleSavedConfigs } from "./agentDefinitions.js";

const seeds = [
  { agentType: "opencode", displayName: "opencode", adapter: "opencode", interactive: { web: true, terminal: true }, saveConfig: { enabled: true }, paths: { config: "/home/opencode/.config/opencode", uploads: "/workspace/uploads" }, llm: { keyEnv: "LLM_API_KEY" }, install: { image: "runtime" }, valid: true },
  { agentType: "claude", displayName: "Claude Code", interactive: { terminal: true }, saveConfig: { enabled: true }, paths: { config: "/home/claude/.claude", uploads: "/workspace/uploads" }, llm: { keyEnv: "ANTHROPIC_API_KEY" }, install: { npm: { package: "@anthropic-ai/claude-code", version: "1.0.0" } }, valid: true },
  { agentType: "codex", displayName: "Codex CLI", interactive: { terminal: true }, saveConfig: { enabled: true }, paths: { config: "/home/codex/.codex", uploads: "/workspace/uploads" }, llm: { keyEnv: "CODEX_API_KEY" }, install: { npm: { package: "@openai/codex", version: "1.0.0" } }, valid: true },
];

test("maps catalog fields for built-in seeds and a synthetic definition", () => {
  const synthetic = { agentType: "fourth", displayName: "Fourth", adapter: "custom", interactive: {}, paths: { uploads: "/data/in" }, saveConfig: { enabled: false }, valid: true };
  for (const seed of [...seeds, synthetic]) assert.equal(definitionFields(seed).id, seed.agentType);
  assert.equal(definitionFields(seeds[0]).interactiveKind, "web");
  assert.equal(definitionFields(seeds[1]).llmKeyEnv, "ANTHROPIC_API_KEY");
  assert.equal(definitionFields(synthetic).uploadsPath, "/data/in");
  assert.equal(definitionFor([...seeds, synthetic], "fourth"), synthetic);
});

test("saved configs use definition ids and declared compatible ids", () => {
  const configs = [{ agentType: "claude" }, { agentType: "custom-claude" }, { agentType: "codex" }];
  assert.deepEqual(compatibleSavedConfigs(configs, { agentType: "claude", saveConfig: { compatibleWith: ["custom-claude"] } }), configs.slice(0, 2));
});
