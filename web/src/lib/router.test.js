import { test } from "node:test";
import assert from "node:assert/strict";
import { parseLocation, pathForView, resolveTab, createRouter, buildAvailableTabs } from "./router.js";

// --- parseLocation tests ---

test("parseLocation: /agents → agents view", () => {
  assert.deepEqual(parseLocation("/agents"), { type: "agents" });
});

test("parseLocation: /agents/<id>/terminal → agent view with tab", () => {
  const view = parseLocation("/agents/abc123/terminal");
  assert.equal(view.type, "agent");
  assert.equal(view.id, "abc123");
  assert.equal(view.tab, "terminal");
});

test("parseLocation: /agents/<id>/shell → agent view with shell tab", () => {
  const view = parseLocation("/agents/xyz-789/shell");
  assert.equal(view.type, "agent");
  assert.equal(view.id, "xyz-789");
  assert.equal(view.tab, "shell");
});

test("resolveTab keeps the metrics tab when it is enabled for the agent", () => {
  assert.deepEqual(resolveTab({ type: "agent", id: "abc123", tab: "metrics" }, ["terminal", "status", "metrics"], false), { type: "agent", id: "abc123", tab: "metrics" });
});

test("resolveTab keeps the network tab when it is available", () => {
  assert.deepEqual(resolveTab({ type: "agent", id: "abc123", tab: "network" }, ["terminal", "status", "metrics", "network"], false), { type: "agent", id: "abc123", tab: "network" });
});

test("parseLocation: /agents/<id>/browser → agent view with browser tab", () => {
  const view = parseLocation("/agents/abc123/browser");
  assert.equal(view.type, "agent");
  assert.equal(view.tab, "browser");
});

test("parseLocation: /agents/<id>/status → agent view with status tab", () => {
  const view = parseLocation("/agents/abc123/status");
  assert.equal(view.type, "agent");
  assert.equal(view.tab, "status");
});

test("parseLocation: /agents/<id>/output → agent view with output tab (task output)", () => {
  const view = parseLocation("/agents/task-001/output");
  assert.equal(view.type, "agent");
  assert.equal(view.id, "task-001");
  assert.equal(view.tab, "output");
});

test("parseLocation: /agents/<id>/unknown-tab → agent view with unknown tab", () => {
  const view = parseLocation("/agents/abc123/unknown");
  assert.equal(view.type, "agent");
  assert.equal(view.tab, "unknown");
});

test("parseLocation: URL-encoded agent ID", () => {
  const id = "my%2Fagent";
  const view = parseLocation(`/agents/${id}/terminal`);
  assert.equal(view.id, "my/agent");
});

test("parseLocation: /settings → settings view", () => {
  assert.deepEqual(parseLocation("/settings"), { type: "settings", group: "defaults" });
});

test("settings group paths parse and build for every group", () => {
  for (const group of ["defaults", "storage", "routing", "policy", "users", "sandbox-permissions", "ask-helper", "chat", "backup", "status"]) {
    const view = { type: "settings", group };
    assert.deepEqual(parseLocation(pathForView(view)), view);
  }
  assert.deepEqual(parseLocation("/settings/unknown"), { type: "settings", group: "defaults" });
});

test("parseLocation and pathForView: /network", () => {
  assert.deepEqual(parseLocation("/network"), { type: "network" });
  assert.equal(pathForView({ type: "network" }), "/network");
});

test("parseLocation: /credentials → credentials view", () => {
  assert.deepEqual(parseLocation("/credentials"), { type: "credentials" });
});

test("parseLocation: /api-keys → api-keys view", () => {
  assert.deepEqual(parseLocation("/api-keys"), { type: "api-keys" });
});

test("parseLocation: /repositories → repositories view", () => {
  assert.deepEqual(parseLocation("/repositories"), { type: "repositories" });
});

test("chat team filters survive URL parsing and building", () => {
  assert.deepEqual(parseLocation("/chat?team=t1"), { type: "chat", team: "t1" });
  assert.deepEqual(parseLocation("/chat/conversations/42?team=t1"), { type: "chat", team: "t1", conversation: "42" });
  assert.equal(pathForView({ type: "chat", team: "t1" }), "/chat?team=t1");
  assert.equal(pathForView({ type: "chat", agent: "a1", team: "t1" }), "/chat?agent=a1&team=t1");
});

test("parseLocation: /saved-configs → saved-configs view", () => {
  assert.deepEqual(parseLocation("/saved-configs"), { type: "saved-configs" });
});

test("parseLocation: /saved-configs/<id>/files → saved-config-files view", () => {
  const view = parseLocation("/saved-configs/my-config/files");
  assert.equal(view.type, "saved-config-files");
  assert.equal(view.name, "my-config");
});

test("parseLocation: URL-encoded saved config name", () => {
  const view = parseLocation("/saved-configs/my%2Fconfig/files");
  assert.equal(view.name, "my/config");
});

test("parseLocation: /chat → chat view", () => {
  assert.deepEqual(parseLocation("/chat"), { type: "chat" });
});

test("parseLocation: /chat?agent=<id> → chat view with agent", () => {
  assert.deepEqual(parseLocation("/chat?agent=abc123"), { type: "chat", agent: "abc123" });
});

test("pathForView: chat → /chat", () => {
  assert.equal(pathForView({ type: "chat" }), "/chat");
});

test("pathForView: chat with agent → /chat?agent=<id>", () => {
  assert.equal(pathForView({ type: "chat", agent: "abc123" }), "/chat?agent=abc123");
});

test("round-trip: chat with agent filter", () => {
  const view = { type: "chat", agent: "my-agent" };
  const path = pathForView(view);
  const parsed = parseLocation(path);
  assert.deepEqual(parsed, view);
});

test("chat conversation and question routes round-trip", () => {
  for (const view of [
    { type: "chat", conversation: "42" },
    { type: "chat", question: "9" },
    { type: "chat", agent: "worker", conversation: "42" },
  ]) {
    assert.deepEqual(parseLocation(pathForView(view)), view);
  }
});

test("parseLocation: /harness → harness view", () => {
  assert.deepEqual(parseLocation("/harness"), { type: "harness" });
});

test("parseLocation: /teams → teams view", () => {
  assert.deepEqual(parseLocation("/teams"), { type: "teams" });
});

test("parseLocation: /login → login view", () => {
  assert.deepEqual(parseLocation("/login"), { type: "login" });
});

test("parseLocation: unknown path → null", () => {
  assert.equal(parseLocation("/unknown"), null);
  assert.equal(parseLocation("/agents/extra/segment/more"), null);
  assert.equal(parseLocation("/foo/bar/baz"), null);
});

// --- pathForView tests ---

test("pathForView: agents → /agents", () => {
  assert.equal(pathForView({ type: "agents" }), "/agents");
});

test("pathForView: agent with tab → /agents/<id>/<tab>", () => {
  assert.equal(pathForView({ type: "agent", id: "abc123", tab: "terminal" }), "/agents/abc123/terminal");
  assert.equal(pathForView({ type: "agent", id: "abc123", tab: "shell" }), "/agents/abc123/shell");
  assert.equal(pathForView({ type: "agent", id: "abc123", tab: "browser" }), "/agents/abc123/browser");
  assert.equal(pathForView({ type: "agent", id: "abc123", tab: "status" }), "/agents/abc123/status");
});

test("pathForView: agent without tab → defaults to terminal", () => {
  assert.equal(pathForView({ type: "agent", id: "abc123" }), "/agents/abc123/terminal");
});

test("pathForView: special chars in agent ID are encoded", () => {
  assert.equal(pathForView({ type: "agent", id: "my/agent", tab: "terminal" }), "/agents/my%2Fagent/terminal");
});

test("pathForView: settings → /settings/<group>, Agent defaults without a group", () => {
  assert.equal(pathForView({ type: "settings" }), "/settings/defaults");
  assert.equal(pathForView({ type: "settings", group: "users" }), "/settings/users");
  assert.deepEqual(parseLocation("/settings/"), { type: "settings", group: "defaults" });
});

test("pathForView: credentials → /credentials", () => {
  assert.equal(pathForView({ type: "credentials" }), "/credentials");
});

test("pathForView: api-keys → /api-keys", () => {
  assert.equal(pathForView({ type: "api-keys" }), "/api-keys");
});

test("pathForView: repositories → /repositories", () => {
  assert.equal(pathForView({ type: "repositories" }), "/repositories");
});

test("pathForView: saved-configs → /saved-configs", () => {
  assert.equal(pathForView({ type: "saved-configs" }), "/saved-configs");
});

test("pathForView: saved-config-files → /saved-configs/<name>/files", () => {
  assert.equal(pathForView({ type: "saved-config-files", name: "my-config" }), "/saved-configs/my-config/files");
});

test("pathForView: special chars in config name are encoded", () => {
  assert.equal(pathForView({ type: "saved-config-files", name: "my/config" }), "/saved-configs/my%2Fconfig/files");
});

test("pathForView: harness → /harness", () => {
  assert.equal(pathForView({ type: "harness" }), "/harness");
});

test("pathForView: teams → /teams", () => {
  assert.equal(pathForView({ type: "teams" }), "/teams");
});

test("pathForView: login → /login", () => {
  assert.equal(pathForView({ type: "login" }), "/login");
});

test("pathForView: unknown type → /agents", () => {
  assert.equal(pathForView({ type: "unknown" }), "/agents");
});

// --- Round-trip tests ---

test("round-trip: parse → pathForView → parse for all view types", () => {
  const views = [
    { type: "agents" },
    { type: "agent", id: "abc123", tab: "terminal" },
    { type: "agent", id: "abc123", tab: "shell" },
    { type: "agent", id: "abc123", tab: "browser" },
    { type: "agent", id: "abc123", tab: "status" },
    { type: "agent", id: "abc123", tab: "output" },
    { type: "settings", group: "defaults" },
    { type: "credentials" },
    { type: "api-keys" },
    { type: "repositories" },
    { type: "saved-configs" },
    { type: "saved-config-files", name: "my-config" },
    { type: "harness" },
    { type: "chat" },
    { type: "teams" },
    { type: "login" },
  ];

  for (const view of views) {
    const path = pathForView(view);
    const parsed = parseLocation(path);
    assert.deepEqual(parsed, view, `Round-trip failed for ${JSON.stringify(view)} → ${path} → ${JSON.stringify(parsed)}`);
  }
});

// --- resolveTab tests ---

test("resolveTab: keeps valid tab (running)", () => {
  const view = resolveTab({ type: "agent", id: "x", tab: "shell" }, ["terminal", "shell", "status"], false, false);
  assert.equal(view.tab, "shell");
});

test("resolveTab: keeps Files for persistent agents when available", () => {
  assert.equal(resolveTab({ type: "agent", id: "x", tab: "files" }, ["terminal", "shell", "files", "status"], false).tab, "files");
  assert.equal(resolveTab({ type: "agent", id: "x", tab: "files" }, ["terminal", "shell", "status"], true).tab, "output");
});

test("resolveTab: falls back for unknown tab", () => {
  const view = resolveTab({ type: "agent", id: "x", tab: "browser" }, ["terminal", "shell", "status"], false, false);
  assert.equal(view.tab, "terminal");
});

test("resolveTab: a running task keeps its pod tabs", () => {
  for (const tab of ["terminal", "shell", "status"]) {
    const view = resolveTab({ type: "agent", id: "x", tab }, ["terminal", "shell", "status"], true, false);
    assert.equal(view.tab, tab);
  }
});

test("resolveTab: a finished task redirects pod tabs to output", () => {
  for (const tab of ["terminal", "shell", "browser"]) {
    const view = resolveTab({ type: "agent", id: "x", tab }, ["terminal", "shell", "status", "browser"], true, true);
    assert.equal(view.tab, "output");
  }
});

test("resolveTab: a finished task keeps its Status tab", () => {
  const view = resolveTab({ type: "agent", id: "x", tab: "status" }, ["terminal", "shell", "status"], true, true);
  assert.equal(view.tab, "status");
});

test("resolveTab: a task keeps the output tab", () => {
  const view = resolveTab({ type: "agent", id: "x", tab: "output" }, ["terminal", "shell", "status"], true);
  assert.equal(view.tab, "output");
});

test("resolveTab: unknown tab on a task → output", () => {
  const view = resolveTab({ type: "agent", id: "x", tab: "nope" }, ["terminal", "shell", "status"], true);
  assert.equal(view.tab, "output");
});

test("resolveTab: output on a non-task → terminal", () => {
  const view = resolveTab({ type: "agent", id: "x", tab: "output" }, ["terminal", "shell", "status"], false);
  assert.equal(view.tab, "terminal");
});

test("parseLocation: /agents/<id> → agent view with no tab", () => {
  const view = parseLocation("/agents/abc123");
  assert.equal(view.type, "agent");
  assert.equal(view.id, "abc123");
  assert.equal(view.tab, undefined);
});

test("resolveTab: no-op for non-agent views", () => {
  const view = resolveTab({ type: "agents" }, [], false);
  assert.deepEqual(view, { type: "agents" });
});

test("resolveTab: no tab specified → terminal for non-task", () => {
  const view = resolveTab({ type: "agent", id: "x" }, ["terminal", "shell"], false);
  assert.equal(view.tab, "terminal");
});

test("resolveTab: no tab specified → output for task", () => {
  const view = resolveTab({ type: "agent", id: "x" }, ["terminal", "shell"], true);
  assert.equal(view.tab, "output");
});

test("resolveTab: a finished task keeps its workspace tab (#294)", () => {
  const view = resolveTab({ type: "agent", id: "x", tab: "workspace" }, ["terminal", "shell", "status"], true, true);
  assert.equal(view.tab, "workspace");
});

test("resolveTab: workspace tab falls back while a task runs or for a persistent agent (#294)", () => {
  assert.equal(resolveTab({ type: "agent", id: "x", tab: "workspace" }, ["terminal", "shell", "status"], true, false).tab, "output");
  assert.equal(resolveTab({ type: "agent", id: "x", tab: "workspace" }, ["terminal", "shell", "status"], false, false).tab, "terminal");
});

// --- buildAvailableTabs tests ---

test("buildAvailableTabs: persistent agent with browser", () => {
  const instance = { spec: { mode: "persistent", capabilities: { browser: {} } } };
  const tabs = buildAvailableTabs(instance);
  assert.ok(tabs.includes("terminal"));
  assert.ok(tabs.includes("files"));
  assert.ok(tabs.includes("browser"));
  assert.ok(tabs.includes("tasks"));
  assert.ok(tabs.includes("status"));
});

test("buildAvailableTabs: persistent code-server agent has IDE after Browser", () => {
  const instance = { spec: { mode: "persistent", capabilities: { browser: {}, "code-server": {} } } };
  const tabs = buildAvailableTabs(instance);
  assert.ok(tabs.includes("ide"));
  assert.ok(tabs.indexOf("ide") > tabs.indexOf("browser"));
});

test("buildAvailableTabs: task agents do not get the IDE tab", () => {
  const instance = { spec: { mode: "task", capabilities: { "code-server": {} } } };
  assert.ok(!buildAvailableTabs(instance).includes("ide"));
});

test("buildAvailableTabs: Chat comes before Tasks, for persistent agents with the capability", () => {
  const tabs = buildAvailableTabs({ spec: { mode: "persistent", capabilities: { chat: {} } } });
  assert.equal(tabs.indexOf("chat") + 1, tabs.indexOf("tasks"));
  assert.ok(!buildAvailableTabs({ spec: { mode: "persistent", capabilities: {} } }).includes("chat"));
  assert.ok(!buildAvailableTabs({ spec: { mode: "task", capabilities: { chat: {} } } }).includes("chat"));
  assert.deepEqual(parseLocation("/agents/abc123/chat"), { type: "agent", id: "abc123", tab: "chat" });
});

test("buildAvailableTabs: task agent without browser", () => {
  const instance = { spec: { mode: "task" } };
  const tabs = buildAvailableTabs(instance);
  assert.ok(!tabs.includes("files"));
  assert.ok(!tabs.includes("browser"));
  assert.ok(!tabs.includes("tasks"));
  assert.ok(tabs.includes("terminal"));
  assert.ok(tabs.includes("status"));
});

test("buildAvailableTabs: proxied surface is kept", () => {
  const instance = {
    spec: { mode: "persistent" },
    surfaceUrls: [{ capability: "web-share", key: "share", proxy: true }],
  };
  const tabs = buildAvailableTabs(instance);
  assert.ok(tabs.includes("surface:web-share:share"));
});

test("buildAvailableTabs: non-proxy surface is excluded", () => {
  const instance = {
    spec: { mode: "persistent" },
    surfaceUrls: [{ capability: "web-share", key: "share", proxy: false }],
  };
  const tabs = buildAvailableTabs(instance);
  assert.ok(!tabs.includes("surface:web-share:share"));
});

test("buildAvailableTabs: surface deep link resolved (tab kept when in list)", () => {
  const instance = {
    spec: { mode: "persistent" },
    surfaceUrls: [{ capability: "web-share", key: "share", proxy: true }],
  };
  const tabs = buildAvailableTabs(instance);
  const resolved = resolveTab({ type: "agent", id: "x", tab: "surface:web-share:share" }, tabs, false);
  assert.equal(resolved.tab, "surface:web-share:share");
});

test("buildAvailableTabs: agent without surface falls back to default tab", () => {
  const instance = { spec: { mode: "persistent" } };
  const tabs = buildAvailableTabs(instance);
  const resolved = resolveTab({ type: "agent", id: "x", tab: "surface:web-share:share" }, tabs, false);
  assert.equal(resolved.tab, "terminal");
});

// --- createRouter: login redirect tests ---
// These tests need a mock window/globalThis for the browser-only router.

function mockWindow(location) {
  const global = globalThis;
  const prevWindow = global.window;
  const prevHistory = global.history;
  const mockHistory = { replaceState: () => {}, pushState: () => {} };
  global.window = { location, history: mockHistory };
  global.history = mockHistory;
  return () => {
    if (prevWindow !== undefined) global.window = prevWindow; else delete global.window;
    if (prevHistory !== undefined) global.history = prevHistory; else delete global.history;
  };
}

test("createRouter: setLoginRedirect stores a deep link", () => {
  const cleanup = mockWindow({ pathname: "/agents/my-agent/terminal", search: "" });
  try {
    const router = createRouter({ setView: () => {}, getLeaveGuard: () => null, getCurrentView: () => null });
    router.setLoginRedirect();
    assert.equal(router.getLoginRedirect(), "/agents/my-agent/terminal");
  } finally {
    cleanup();
  }
});

test("createRouter: setLoginRedirect does NOT store /login (#729)", () => {
  const cleanup = mockWindow({ pathname: "/login", search: "" });
  try {
    const router = createRouter({ setView: () => {}, getLeaveGuard: () => null, getCurrentView: () => null });
    router.setLoginRedirect();
    assert.equal(router.getLoginRedirect(), null);
  } finally {
    cleanup();
  }
});

test("createRouter: getLoginRedirect returns and clears (#729)", () => {
  const cleanup = mockWindow({ pathname: "/settings", search: "" });
  try {
    const router = createRouter({ setView: () => {}, getLeaveGuard: () => null, getCurrentView: () => null });
    router.setLoginRedirect();
    assert.equal(router.getLoginRedirect(), "/settings");
    assert.equal(router.getLoginRedirect(), null);
  } finally {
    cleanup();
  }
});

test("createRouter: validates an explicit login return path", () => {
  const cleanup = mockWindow({ pathname: "/login", search: "" });
  try {
    const router = createRouter({ setView() {} });
    router.setLoginRedirect("/api/surface-auth/start?state=ok");
    assert.equal(router.getLoginRedirect(), "/api/surface-auth/start?state=ok");
    router.setLoginRedirect("//outside.example/");
    assert.equal(router.getLoginRedirect(), null);
  } finally {
    cleanup();
  }
});
