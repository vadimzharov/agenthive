import { test } from "node:test";
import assert from "node:assert/strict";
import { isBuiltIn, isOfferable, pruneCapabilities } from "./capabilityCompat.js";

const terminalCap = {
  id: "terminal",
  displayName: "Terminal",
  compatibility: {
    agentTypes: ["*"],
    modes: ["persistent"],
    builtInFor: ["claude", "codex"],
  },
};

const toolboxCap = {
  id: "toolbox",
  displayName: "Toolbox",
  compatibility: {
    agentTypes: ["*"],
    modes: ["persistent", "task"],
  },
};

const browserCap = {
  id: "browser",
  displayName: "Browser",
  compatibility: {
    agentTypes: ["*"],
    modes: ["persistent"],
  },
};

const catalog = [terminalCap, toolboxCap, browserCap];

// --- isBuiltIn ---

test("isBuiltIn: terminal is built-in for claude", () => {
  assert.strictEqual(isBuiltIn(terminalCap, "claude"), true);
});

test("isBuiltIn: terminal is built-in for codex", () => {
  assert.strictEqual(isBuiltIn(terminalCap, "codex"), true);
});

test("isBuiltIn: terminal is NOT built-in for opencode", () => {
  assert.strictEqual(isBuiltIn(terminalCap, "opencode"), false);
});

test("isBuiltIn: toolbox is not built-in for any agent", () => {
  assert.strictEqual(isBuiltIn(toolboxCap, "claude"), false);
  assert.strictEqual(isBuiltIn(toolboxCap, "opencode"), false);
});

// --- isOfferable ---

test("isOfferable: terminal is NOT offerable for claude persistent", () => {
  assert.strictEqual(isOfferable(terminalCap, "claude", "persistent"), false);
});

test("isOfferable: terminal is NOT offerable for codex persistent", () => {
  assert.strictEqual(isOfferable(terminalCap, "codex", "persistent"), false);
});

test("isOfferable: terminal IS offerable for opencode persistent", () => {
  assert.strictEqual(isOfferable(terminalCap, "opencode", "persistent"), true);
});

test("isOfferable: terminal is NOT offerable for opencode task (mode mismatch)", () => {
  assert.strictEqual(isOfferable(terminalCap, "opencode", "task"), false);
});

test("isOfferable: toolbox is offerable for all agents and modes", () => {
  assert.strictEqual(isOfferable(toolboxCap, "claude", "persistent"), true);
  assert.strictEqual(isOfferable(toolboxCap, "claude", "task"), true);
  assert.strictEqual(isOfferable(toolboxCap, "opencode", "persistent"), true);
  assert.strictEqual(isOfferable(toolboxCap, "opencode", "task"), true);
});

// --- pruneCapabilities ---

test("pruneCapabilities: pruning {toolbox:{}, terminal:{}} for claude persistent keeps both (terminal is built-in and compatible)", () => {
  const selected = { toolbox: { delivery: "copy" }, terminal: {} };
  const result = pruneCapabilities(selected, catalog, "claude", "persistent");
  assert.deepStrictEqual(result, { toolbox: { delivery: "copy" }, terminal: {} });
});

test("pruneCapabilities: pruning for claude task drops terminal (mode mismatch)", () => {
  const selected = { toolbox: { delivery: "copy" }, terminal: {} };
  const result = pruneCapabilities(selected, catalog, "claude", "task");
  assert.deepStrictEqual(result, { toolbox: { delivery: "copy" } });
});

test("pruneCapabilities: pruning for opencode persistent keeps both toolbox and terminal", () => {
  const selected = { toolbox: { delivery: "copy" }, terminal: {} };
  const result = pruneCapabilities(selected, catalog, "opencode", "persistent");
  assert.deepStrictEqual(result, { toolbox: { delivery: "copy" }, terminal: {} });
});

test("pruneCapabilities: pruning for opencode task drops terminal (mode mismatch)", () => {
  const selected = { toolbox: { delivery: "copy" }, terminal: {} };
  const result = pruneCapabilities(selected, catalog, "opencode", "task");
  assert.deepStrictEqual(result, { toolbox: { delivery: "copy" } });
});

test("pruneCapabilities: keeps unknown capabilities not in catalog", () => {
  const selected = { toolbox: { delivery: "copy" }, unknown: { foo: "bar" } };
  const result = pruneCapabilities(selected, catalog, "claude", "persistent");
  assert.deepStrictEqual(result, { toolbox: { delivery: "copy" }, unknown: { foo: "bar" } });
});

test("pruneCapabilities: handles null/empty selected", () => {
  assert.deepStrictEqual(pruneCapabilities(null, catalog, "claude", "persistent"), {});
  assert.deepStrictEqual(pruneCapabilities({}, catalog, "claude", "persistent"), {});
});
