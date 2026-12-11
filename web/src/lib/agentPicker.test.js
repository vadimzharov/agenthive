import test from "node:test";
import assert from "node:assert/strict";
import { builtInTiles, customAgents, searchAgents, resolveSelectionForMode, lockedTile, eventTargetIsAgentPickerPopup } from "./agentPicker.js";

const builtIn = (name, modes) => ({
  agentType: name,
  name,
  displayName: name === "opencode" ? "opencode" : name === "claude" ? "Claude Code" : name === "codex" ? "Codex CLI" : "pi",
  hiveLabel: name === "opencode" ? "OC" : name === "claude" ? "CC" : name === "codex" ? "CX" : "PI",
  summary: `${name} agent`,
  hint: "",
  icon: null,
  modes: modes || ["persistent", "task"],
  valid: true,
  origin: "built-in",
});

const custom = (name, modes) => ({
  agentType: name,
  name,
  displayName: `My ${name}`,
  hiveLabel: name.slice(0, 2).toUpperCase(),
  summary: `Custom ${name} agent`,
  hint: "",
  icon: null,
  modes: modes || ["persistent", "task"],
  valid: true,
  origin: "custom",
});

const defs = [
  builtIn("opencode"),
  builtIn("claude"),
  builtIn("codex"),
  builtIn("pi"),
  custom("my-claude"),
  custom("task-only", ["task"]),
];

// Invalid definition (should be excluded)
const invalidDef = { ...builtIn("broken"), valid: false };

// Built-in with only persistent mode
const persistentOnly = { ...builtIn("persist-only"), modes: ["persistent"] };

test("eventTargetIsAgentPickerPopup identifies targets inside the popup", () => {
  assert.equal(eventTargetIsAgentPickerPopup({ closest: (selector) => selector === "[data-agent-picker-popup]" }), true);
  assert.equal(eventTargetIsAgentPickerPopup({ closest: () => null }), false);
  assert.equal(eventTargetIsAgentPickerPopup(null), false);
  assert.equal(eventTargetIsAgentPickerPopup({}), false);
});

test("builtInTiles returns only valid built-in definitions supporting the mode", () => {
  const tiles = builtInTiles(defs, "persistent");
  assert.equal(tiles.length, 4);
  assert.equal(tiles[0].agentType, "opencode");
  assert.equal(tiles[3].agentType, "pi");
  // Custom agents are excluded
  for (const t of tiles) assert.equal(t.origin, undefined);
});

test("builtInTiles filters by mode", () => {
  const withTaskOnly = [...defs, persistentOnly];
  const persistent = builtInTiles(withTaskOnly, "persistent");
  assert.equal(persistent.length, 5); // 4 built-ins + persist-only
  const task = builtInTiles(withTaskOnly, "task");
  assert.equal(task.length, 4); // persist-only excluded
});

test("customAgents returns only valid custom definitions supporting the mode", () => {
  const agents = customAgents(defs, "persistent");
  assert.equal(agents.length, 1);
  assert.equal(agents[0].agentType, "my-claude");
});

test("customAgents filters by mode - task-only excluded from persistent", () => {
  const persistent = customAgents(defs, "persistent");
  assert.equal(persistent.length, 1);
  assert.equal(persistent[0].agentType, "my-claude");

  const task = customAgents(defs, "task");
  assert.equal(task.length, 2);
});

test("invalid definitions are excluded from both tiles and custom agents", () => {
  const allDefs = [...defs, invalidDef];
  assert.equal(builtInTiles(allDefs, "persistent").length, 4);
  assert.equal(customAgents(allDefs, "persistent").length, 1);
});

test("searchAgents filters case-insensitively on displayName, summary, name, agentType", () => {
  const list = customAgents(defs, "persistent");
  assert.equal(searchAgents(list, "claude").length, 1);
  assert.equal(searchAgents(list, "CLAUDE").length, 1);
  assert.equal(searchAgents(list, "custom").length, 1);
  assert.equal(searchAgents(list, "my-claude").length, 1);
  assert.equal(searchAgents(list, "nonexistent").length, 0);
  assert.equal(searchAgents(list, "").length, 1);
  assert.equal(searchAgents(list, null).length, 1);
});

test("searchAgents works on built-in tiles too", () => {
  const tiles = builtInTiles(defs, "persistent");
  assert.equal(searchAgents(tiles, "opencode").length, 1);
  assert.equal(searchAgents(tiles, "code").length, 3); // "opencode", "Claude Code", "Codex CLI"
  assert.equal(searchAgents(tiles, "agent").length, 4); // all have "agent" in summary
});

test("resolveSelectionForMode keeps a valid selection", () => {
  const result = resolveSelectionForMode(defs, "opencode", "persistent");
  assert.equal(result.agentType, "opencode");
  assert.equal(result.cleared, false);
});

test("resolveSelectionForMode clears an unsupported selection and falls back", () => {
  // task-only agent in persistent mode
  const result = resolveSelectionForMode(defs, "task-only", "persistent");
  assert.equal(result.agentType, "opencode"); // first built-in tile
  assert.equal(result.cleared, true);
});

test("resolveSelectionForMode clears a missing agentType and falls back", () => {
  const result = resolveSelectionForMode(defs, "nonexistent", "persistent");
  assert.equal(result.agentType, "opencode");
  assert.equal(result.cleared, true);
});

test("resolveSelectionForMode returns empty when no built-in supports the mode", () => {
  const emptyDefs = [custom("only-custom")];
  const result = resolveSelectionForMode(emptyDefs, "nonexistent", "persistent");
  assert.equal(result.agentType, "");
  assert.equal(result.cleared, true);
});

test("lockedTile returns definition data for a known agent", () => {
  const tile = lockedTile(defs, "my-claude");
  assert.equal(tile.agentType, "my-claude");
  assert.equal(tile.displayName, "My my-claude");
  assert.equal(tile.hiveLabel, "MY");
});

test("lockedTile returns raw agentType fallback for unknown agent", () => {
  const tile = lockedTile(defs, "unknown-agent");
  assert.equal(tile.agentType, "unknown-agent");
  assert.equal(tile.displayName, "unknown-agent");
  assert.equal(tile.hiveLabel, "UN");
});

test("definitions with empty modes support all modes", () => {
  const noModes = { ...builtIn("no-modes"), modes: [] };
  const defsNoModes = [...defs, noModes];
  assert.equal(builtInTiles(defsNoModes, "persistent").length, 5);
  assert.equal(builtInTiles(defsNoModes, "task").length, 5);
});

test("builtInTiles and customAgents handle null/undefined input", () => {
  assert.deepEqual(builtInTiles(null, "persistent"), []);
  assert.deepEqual(builtInTiles(undefined, "persistent"), []);
  assert.deepEqual(customAgents(null, "persistent"), []);
  assert.deepEqual(customAgents(undefined, "persistent"), []);
});

test("resolveSelectionForMode handles invalid definition selection", () => {
  // An invalid built-in that used to be valid
  const allDefs = [...defs, invalidDef];
  const result = resolveSelectionForMode(allDefs, "broken", "persistent");
  assert.equal(result.cleared, true);
  assert.equal(result.agentType, "opencode");
});
