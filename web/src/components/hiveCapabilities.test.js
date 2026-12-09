import assert from "node:assert/strict";
import test from "node:test";
import { CAPABILITIES, isCapabilityOn } from "./hiveCapabilities.js";
import { setAgentDefinitionsForTests } from "../lib/agentDefinitions.js";

setAgentDefinitionsForTests([
  { agentType: "opencode", interactive: { web: true } },
  { agentType: "claude", interactive: { terminal: true } },
  { agentType: "codex", interactive: { terminal: true } },
]);

const agentTypes = ["opencode", "claude", "codex"];
const nonTerminalCapabilities = CAPABILITIES.filter(({ key }) => key !== "terminal");

test("all non-terminal built-in indicators follow capability-map presence", () => {
  for (const agentType of agentTypes) {
    for (const cap of nonTerminalCapabilities) {
      assert.equal(
        isCapabilityOn({ spec: { agentType, capabilities: { [cap.key]: {} } } }, cap),
        true,
        `${agentType} ${cap.key} should be on for an empty settings object`,
      );
      for (const value of [undefined, null]) {
        const capabilities = value === undefined ? {} : { [cap.key]: value };
        assert.equal(
          isCapabilityOn({ spec: { agentType, capabilities } }, cap),
          false,
          `${agentType} ${cap.key} should be off when absent or null`,
        );
      }
    }
  }
});

test("terminal defaults on for Claude and Codex, and follows the map for OpenCode", () => {
  const terminal = CAPABILITIES.find(({ key }) => key === "terminal");
  for (const agentType of ["claude", "codex"]) {
    for (const capabilities of [undefined, {}, { terminal: null }]) {
      assert.equal(isCapabilityOn({ spec: { agentType, capabilities } }, terminal), true);
    }
  }

  assert.equal(isCapabilityOn({ spec: { agentType: "opencode", capabilities: { terminal: {} } } }, terminal), true);
  assert.equal(isCapabilityOn({ spec: { agentType: "opencode", capabilities: { terminal: null } } }, terminal), false);
  assert.equal(isCapabilityOn({ spec: { agentType: "opencode", capabilities: {} } }, terminal), false);
});

test("terminal and toolbox remain agent-type aware without an image affecting toolbox state", () => {
  const terminal = CAPABILITIES.find(({ key }) => key === "terminal");
  const toolbox = CAPABILITIES.find(({ key }) => key === "toolbox");
  for (const agentType of agentTypes) {
    assert.equal(
      isCapabilityOn({ spec: { agentType, capabilities: { toolbox: {}, terminal: {} }, toolsImageRepository: "tools", toolsImageTag: "tag" } }, toolbox),
      true,
    );
    assert.equal(isCapabilityOn({ spec: { agentType, capabilities: { toolbox: null } } }, toolbox), false);
    assert.equal(isCapabilityOn({ spec: { agentType, capabilities: { terminal: {} } } }, terminal), true);
  }
});
