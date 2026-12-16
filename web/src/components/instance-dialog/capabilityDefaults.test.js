import test from "node:test";
import assert from "node:assert/strict";
import { initialCapabilitySettings } from "./capabilityDefaults.js";

test("opts in only surface settings when a domain is configured", () => {
  assert.deepEqual(initialCapabilitySettings({ settings: [
    { key: "ide", type: "surface", defaultExternal: true },
    { key: "share", type: "surface", defaultExternal: false },
    { key: "flag", type: "bool", defaultExternal: true },
  ] }, "agents.example.test"), { ide: { external: true } });
});

test("missing domain and omitted default leave surfaces unchecked", () => {
  const capability = { settings: [{ key: "web", type: "surface", defaultExternal: true }, { key: "other", type: "surface" }] };
  assert.deepEqual(initialCapabilitySettings(capability, ""), {});
  assert.deepEqual(initialCapabilitySettings(capability, undefined), {});
});
