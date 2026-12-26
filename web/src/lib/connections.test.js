import { test } from "node:test";
import assert from "node:assert/strict";
import { connectionItems, connectionsDisabledReason, unexposedSurfaceReason } from "./connections.js";
import { setAgentDefinitionsForTests } from "./agentDefinitions.js";

setAgentDefinitionsForTests([
  { agentType: "opencode", adapter: "opencode", interactive: { web: true, terminal: true } },
  { agentType: "claude", interactive: { terminal: true } },
  { agentType: "codex", interactive: { terminal: true } },
]);

const instance = (spec, extra = {}) => ({ spec, ...extra });

test("opencode with terminal and browser: Terminal, Web UI, Browser", () => {
  const items = connectionItems(instance(
    { agentType: "opencode", opencodeTerminalEnabled: true },
    { opencodeTerminalUrl: "https://tty", url: "https://ui", browserUrl: "https://browser" },
  ));
  assert.deepEqual(items.map((i) => i.name), ["Terminal", "Web UI", "Browser"]);
  assert.equal(items[0].url, "https://tty");
  assert.equal(items[0].username, "admin");
  assert.equal(items[0].passwordKey, "serverPassword");
  assert.equal(items[1].username, "opencode");
  assert.equal(items[1].passwordKey, "serverPassword");
  assert.equal(items[2].passwordKey, "browserPassword");
});

test("opencode without terminal: Web UI, Browser", () => {
  const items = connectionItems(instance(
    { agentType: "opencode" },
    { url: "https://ui", browserUrl: "https://browser" },
  ));
  assert.deepEqual(items.map((i) => i.name), ["Web UI", "Browser"]);
});

test("protected opencode web UI shows sign-in and no credentials", () => {
  const [webUI] = connectionItems(instance(
    { agentType: "opencode", ingressAuth: "agenthive" },
    { url: "https://ui" },
  ));
  assert.equal(webUI.name, "Web UI");
  assert.equal(webUI.signIn, true);
  assert.equal(webUI.username, null);
  assert.equal(webUI.passwordKey, null);
});

test("claude without browser: Terminal only", () => {
  const items = connectionItems(instance(
    { agentType: "claude" },
    { url: "https://tty" },
  ));
  assert.deepEqual(items.map((i) => i.name), ["Terminal"]);
  assert.equal(items[0].passwordKey, "serverPassword");
});

test("extension surfaces are included", () => {
  const ide = { capability: "code-server", key: "ide", label: "code-server IDE", url: "https://ide", password: true };
  const share = { capability: "web-share", key: "share", label: "Web share", url: "https://share", username: "share", password: true };
  const items = connectionItems(instance(
    { agentType: "codex" },
    { url: "https://tty", surfaceUrls: [ide, share] },
  ));
  assert.deepEqual(items.map((i) => i.name), ["Terminal", "code-server IDE", "Web share"]);
  assert.equal(items[1].passwordKey, "surfaces.code-server.ide");
  assert.equal(items[2].username, "share");
  assert.equal(items[2].passwordKey, "surfaces.web-share.share");
});

test("extension surface without password has no passwordKey", () => {
  const items = connectionItems(instance(
    { agentType: "codex" },
    { url: "https://tty", surfaceUrls: [{ capability: "web-share", key: "share", label: "Web share", url: "https://share", password: false }] },
  ));
  assert.equal(items[1].passwordKey, null);
});

test("protected extension surface shows AgentHive sign-in without credentials", () => {
  const items = connectionItems(instance(
    { agentType: "codex" },
    { url: "https://tty", surfaceUrls: [{ capability: "web-share", key: "share", label: "Web share", url: "https://share", username: "share", password: true, auth: "agenthive" }] },
  ));
  assert.equal(items[1].signIn, true);
  assert.equal(items[1].username, null);
  assert.equal(items[1].passwordKey, null);
});

test("no URLs returns empty items", () => {
  assert.deepEqual(connectionItems(instance({ agentType: "opencode" })), []);
});

test("proxy-only extension surface with empty url is skipped", () => {
  const proxyOnly = { capability: "web-share", key: "share", label: "Web share", url: "", proxy: true, password: true };
  const items = connectionItems(instance(
    { agentType: "codex" },
    { url: "https://tty", surfaceUrls: [proxyOnly] },
  ));
  // Only Terminal, no Web share entry (proxy-only surfaces are skipped).
  assert.deepEqual(items.map((i) => i.name), ["Terminal"]);
});

test("connectionsDisabledReason: empty when items exist", () => {
  assert.equal(
    connectionsDisabledReason(instance(
      { agentType: "claude" },
      { phase: "Running", url: "https://tty" },
    )),
    "",
  );
});

test("connectionsDisabledReason: provisioning", () => {
  assert.equal(
    connectionsDisabledReason(instance({ agentType: "opencode" }, { phase: "Provisioning" })),
    "No connections yet: the agent is still starting",
  );
});

test("connectionsDisabledReason: updating", () => {
  assert.equal(
    connectionsDisabledReason(instance({ agentType: "opencode" }, { phase: "Updating" })),
    "No connections yet: the agent is still starting",
  );
});

test("connectionsDisabledReason: stopped", () => {
  assert.equal(
    connectionsDisabledReason(instance({ agentType: "opencode", stopped: true }, { phase: "Stopped" })),
    "No connections: start the agent",
  );
});

test("connectionsDisabledReason: no URLs, running", () => {
  assert.equal(
    connectionsDisabledReason(instance({ agentType: "opencode" }, { phase: "Running" })),
    "No connections: the agent has no URLs yet",
  );
});

// #857: the API keeps returning an agent's URLs while it's stopped or
// starting, so those states win over the item list.
const withUrls = (spec, extra) => instance(
  { agentType: "codex", ...spec },
  { url: "https://tty", surfaceUrls: [{ capability: "code-server", key: "ide", label: "code-server IDE", url: "https://ide", password: true }], ...extra },
);

test("connectionsDisabledReason: stopped agent with URLs is disabled", () => {
  assert.equal(connectionsDisabledReason(withUrls({ stopped: true }, { phase: "Stopped" })), "No connections: start the agent");
  assert.equal(connectionsDisabledReason(withUrls({ stopped: true }, { phase: "Running" })), "No connections: start the agent");
  assert.equal(connectionsDisabledReason(withUrls({}, { phase: "Stopping" })), "No connections: start the agent");
});

test("connectionsDisabledReason: starting agent with URLs is disabled", () => {
  for (const phase of ["Provisioning", "Updating", "Starting"]) {
    assert.equal(connectionsDisabledReason(withUrls({}, { phase })), "No connections yet: the agent is still starting", phase);
  }
});

test("connectionsDisabledReason: deleting agent with URLs is disabled", () => {
  assert.equal(connectionsDisabledReason(withUrls({}, { phase: "Deleting" })), "No connections: the agent is being deleted");
});

test("connectionsDisabledReason: running or degraded agent with URLs is enabled", () => {
  assert.equal(connectionsDisabledReason(withUrls({}, { phase: "Running" })), "");
  assert.equal(connectionsDisabledReason(withUrls({}, { phase: "Degraded" })), "");
});

test("disabled reason names first enabled unexposed capability surface", () => {
  const catalog = [
    { id: "code-server", displayName: "code-server", settings: [{ key: "ide", type: "surface", label: "IDE web UI" }] },
    { id: "web-share", displayName: "Web share", settings: [{ key: "share", type: "surface", label: "Share web server" }] },
  ];
  const inst = instance({ agentType: "claude", capabilities: { "code-server": {}, "web-share": {} } });
  assert.equal(unexposedSurfaceReason(inst, catalog), "No connections: turn on IDE web UI in the code-server capability");
  assert.equal(connectionsDisabledReason(inst, catalog), "No connections: turn on IDE web UI in the code-server capability");
});

test("disabled reason remains generic without a qualifying hidden surface", () => {
  const catalog = [{ id: "code-server", settings: [{ key: "ide", type: "surface" }] }];
  assert.equal(connectionsDisabledReason(instance({ agentType: "claude", capabilities: { "code-server": { ide: { external: true } } } }), catalog), "No connections: the agent has no URLs yet");
});
