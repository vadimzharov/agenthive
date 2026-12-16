import test from "node:test";
import assert from "node:assert/strict";
import { connectionsDisabledReason, unexposedSurfaceReason } from "./connections.js";

const instance = (capabilities, phase = "Running") => ({ phase, spec: { agentType: "claude", capabilities }, surfaceUrls: [] });
const catalog = [
  { id: "code-server", displayName: "code-server", settings: [{ key: "ide", type: "surface", label: "IDE web UI" }] },
  { id: "web-share", displayName: "Web share", settings: [{ key: "share", type: "surface", label: "Share web server" }] },
];

test("names the first enabled, unexposed capability surface in catalog order", () => {
  assert.equal(unexposedSurfaceReason(instance({ "code-server": {}, "web-share": {} }), catalog), "No connections: turn on IDE web UI in the code-server capability");
});

test("keeps generic reason if no eligible unexposed surface exists", () => {
  assert.equal(connectionsDisabledReason(instance({ "code-server": { ide: { external: true } } }), catalog), "No connections: the agent has no URLs yet");
  assert.equal(unexposedSurfaceReason(instance({}), catalog), "");
});

test("lifecycle reason has precedence over capability settings", () => {
  assert.equal(connectionsDisabledReason(instance({ "code-server": {} }, "Starting"), catalog), "No connections yet: the agent is still starting");
});
