import test from "node:test";
import assert from "node:assert/strict";
import { opencodeConfigDisplayPath, opencodeIsReadOnly, stripOpencodeSeedUpdateFields } from "./opencodeConfig.js";

test("OpenCode config and LLM settings become read-only only while editing OpenCode", () => {
  assert.equal(opencodeIsReadOnly(true, "opencode"), true);
  assert.equal(opencodeIsReadOnly(false, "opencode"), false);
  assert.equal(opencodeIsReadOnly(true, "claude"), false);
});

test("OpenCode Update payload omits create-time seed fields while other requests retain them", () => {
  const payload = { opencodeConfigJson: "{}", llmBaseUrl: "https://gateway.example", llmModels: ["model"], name: "agent" };
  assert.deepEqual(stripOpencodeSeedUpdateFields(payload, false, "opencode"), { name: "agent" });
  assert.deepEqual(stripOpencodeSeedUpdateFields(payload, true, "opencode"), payload);
  assert.deepEqual(stripOpencodeSeedUpdateFields(payload, false, "claude"), payload);
  assert.deepEqual(payload, { opencodeConfigJson: "{}", llmBaseUrl: "https://gateway.example", llmModels: ["model"], name: "agent" });
});

test("OpenCode TTY hint path comes from the definition file catalog", () => {
  assert.equal(opencodeConfigDisplayPath({
    user: { home: "/home/opencode" },
    files: [{ path: "/home/opencode/.config/opencode/opencode.json", fromAdapter: true }],
  }), "~/.config/opencode/opencode.json");
});
