import test from "node:test";
import assert from "node:assert/strict";
import { readTerminalSession, rememberTerminalSession, resolveTerminalSession } from "./terminalSessionState.js";

test("terminal tab preference is stored per agent", () => {
  const values = new Map();
  const storage = { getItem: (key) => values.get(key) ?? null, setItem: (key, value) => values.set(key, value) };
  rememberTerminalSession("agent-a", "tab-2", storage);
  assert.equal(readTerminalSession("agent-a", storage), "tab-2");
  assert.equal(readTerminalSession("agent-b", storage), "agent");
});

test("missing saved terminal tabs fall back to agent", () => {
  assert.equal(resolveTerminalSession("tab-2", ["agent", "tab-2"]), "tab-2");
  assert.equal(resolveTerminalSession("tab-2", ["agent"]), "agent");
});
