import { test } from "node:test";
import assert from "node:assert/strict";
import { hasPasswordProtectedServerURL, ingressAuthForCreate, passwordButtons, passwordFor, SURFACE_AUTH, surfaceAuthIssueLabel, surfaceAuthSelectState, surfaceUrls, surfaceValueOnExposure, withDefaultSurfaceAuth } from "./surfaceAuth.js";
import { resetAgentDefinitionsForTests, setAgentDefinitionsForTests } from "./agentDefinitions.js";

setAgentDefinitionsForTests([
  { agentType: "opencode", adapter: "opencode", interactive: { web: true, terminal: true } },
  { agentType: "claude", interactive: { terminal: true } },
  { agentType: "codex", interactive: { terminal: true } },
]);

const instance = (spec, extra = {}) => ({ spec, ...extra });

test("ingress auth applies the create default only to an unchosen value", () => {
  assert.equal(ingressAuthForCreate("", "agenthive", true), "agenthive", "new agent default");
  assert.equal(ingressAuthForCreate("password", "agenthive", true), "password", "template Password choice");
  assert.equal(ingressAuthForCreate("agenthive", "password", true), "agenthive", "template sign-in choice");
  assert.equal(ingressAuthForCreate("", "password", true), "", "template without a value and Password default");
  assert.equal(ingressAuthForCreate("", "agenthive", false), "", "sign-in unavailable");
});

test("password-protected server URL detection covers the four web UI and terminal auth combinations", () => {
  const hasPasswordURL = (webUiAuth, terminalAuth) => hasPasswordProtectedServerURL({
    opencodeAdapter: true,
    webUiExternal: true,
    webUiAuth,
    terminalExternal: true,
    terminalAuth,
  });
  assert.equal(hasPasswordURL("password", "password"), true);
  assert.equal(hasPasswordURL("password", "agenthive"), true);
  assert.equal(hasPasswordURL("agenthive", "password"), true);
  assert.equal(hasPasswordURL("agenthive", "agenthive"), false);
  assert.equal(hasPasswordProtectedServerURL({ opencodeAdapter: false, webUiExternal: true, webUiAuth: "password" }), true);
});

test("password field visibility keeps terminal agents and custom web definitions", () => {
  assert.equal(hasPasswordProtectedServerURL({
    opencodeAdapter: false, terminalIsMain: true, terminalExternal: true, terminalAuth: "password",
  }), true, "Claude Code terminal main URL needs a password");
  assert.equal(hasPasswordProtectedServerURL({
    opencodeAdapter: false, terminalIsMain: true, terminalExternal: true, terminalAuth: "agenthive",
  }), false, "AgentHive sign-in protects a terminal main URL");
  assert.equal(hasPasswordProtectedServerURL({
    opencodeAdapter: false, terminalIsMain: false, webUiExternal: true, webUiAuth: "password",
  }), true, "custom web definition main URL needs a password");
});

test("surface URLs match the Agents table and agent header fields", () => {
  const urls = surfaceUrls(instance(
    { agentType: "opencode", opencodeTerminalEnabled: true },
    { terminalEnabled: true, opencodeTerminalUrl: "https://tty", url: "https://ui", browserUrl: "https://browser", codeServerUrl: "https://ide" },
  ));
  assert.deepEqual(urls, {
    terminal: { href: "https://tty", surface: "tty", auth: "password" },
    webUi: { href: "https://ui", surface: "ui", auth: "password" },
    browser: { href: "https://browser", surface: "browser", auth: "password" },
  });
});

test("Claude without a browser exposes one TTY password button", () => {
  assert.deepEqual(passwordButtons(instance({ agentType: "claude" }, { terminalEnabled: true, url: "https://tty" })), [
    { label: "Copy TTY password", passwordKey: "serverPassword", usernames: ["admin"] },
  ]);
});

test("opencode terminal and browser group the server password and separate browser password", () => {
  assert.deepEqual(passwordButtons(instance(
    { agentType: "opencode", opencodeTerminalEnabled: true },
    { terminalEnabled: true, opencodeTerminalUrl: "https://tty", url: "https://ui", browserUrl: "https://browser" },
  )), [
    { label: "Copy UI/TTY password", passwordKey: "serverPassword", usernames: ["admin", "opencode"] },
    { label: "Copy browser password", passwordKey: "browserPassword", usernames: ["admin"] },
  ]);
});

test("protected opencode web UI hides the shared password unless its terminal still uses it", () => {
  const protectedUI = instance({ agentType: "opencode", ingressAuth: "agenthive", opencodeTerminalEnabled: true }, {
    terminalEnabled: true, opencodeTerminalUrl: "https://tty", url: "https://ui",
  });
  assert.equal(surfaceUrls(protectedUI).webUi.auth, "agenthive");
  assert.deepEqual(passwordButtons(protectedUI), [
    { label: "Copy TTY password", passwordKey: "serverPassword", usernames: ["admin"] },
  ]);
  const protectedBoth = instance({ agentType: "opencode", ingressAuth: "agenthive" }, { url: "https://ui" });
  assert.deepEqual(passwordButtons(protectedBoth), []);
});

const ide = { capability: "code-server", key: "ide", label: "code-server IDE", url: "https://ide", password: true };
const share = { capability: "web-share", key: "share", label: "Web share", url: "https://share", username: "share", password: true };

test("extension surfaces get their own password buttons, with their username", () => {
  assert.deepEqual(passwordButtons(instance({ agentType: "codex" }, { codeServerUrl: "https://ide", surfaceUrls: [ide, share] })), [
    { label: "Copy code-server IDE password", passwordKey: "surfaces.code-server.ide", usernames: [null] },
    { label: "Copy Web share password", passwordKey: "surfaces.web-share.share", usernames: ["share"] },
  ]);
});

test("an extension surface without a password gets no button", () => {
  assert.deepEqual(passwordButtons(instance({ agentType: "codex" }, { surfaceUrls: [{ ...share, password: false }] })), []);
});

test("proxy-only extension surface with empty url gets no password button", () => {
  const proxyOnly = { capability: "web-share", key: "share", label: "Web share", url: "", proxy: true, password: true, username: "share" };
  assert.deepEqual(passwordButtons(instance({ agentType: "codex" }, { surfaceUrls: [proxyOnly] })), []);
});

test("passwordFor reads top-level and per-surface passwords", () => {
  const pw = { serverPassword: "s", surfaces: { "web-share": { share: "w" } } };
  assert.equal(passwordFor(pw, "serverPassword"), "s");
  assert.equal(passwordFor(pw, "surfaces.web-share.share"), "w");
  assert.equal(passwordFor(pw, "surfaces.code-server.ide"), "");
});

test("the browser never uses the server password", () => {
  assert.notEqual(SURFACE_AUTH.browser.passwordKey, "serverPassword");
});

test("button labels are unique for an instance", () => {
  const buttons = passwordButtons(instance(
    { agentType: "opencode", opencodeTerminalEnabled: true },
    { terminalEnabled: true, opencodeTerminalUrl: "https://tty", url: "https://ui", browserUrl: "https://browser", surfaceUrls: [ide, share] },
  ));
  assert.equal(new Set(buttons.map(({ label }) => label)).size, buttons.length);
});

test("a web agent with the terminal capability keeps its main URL as the web UI", () => {
  setAgentDefinitionsForTests([
    { agentType: "opencode", adapter: "opencode", interactive: { web: true, terminal: false } },
    { agentType: "claude", interactive: { terminal: true, web: false } },
  ]);
  try {
    assert.deepEqual(surfaceUrls(instance(
      { agentType: "opencode", capabilities: { terminal: {} } },
      { url: "https://ui", opencodeTerminalUrl: "https://tty" },
    )), {
      terminal: { href: "https://tty", surface: "tty", auth: "password" },
      webUi: { href: "https://ui", surface: "ui", auth: "password" },
      browser: { href: undefined, surface: "browser", auth: "password" },
    });
    assert.equal(surfaceUrls(instance({ agentType: "claude", capabilities: { terminal: {} } }, { url: "https://tty" })).terminal.href, "https://tty");
    // Before the definitions load, the terminal capability marks a TTY agent.
    resetAgentDefinitionsForTests();
    assert.equal(surfaceUrls(instance({ agentType: "claude", capabilities: { terminal: {} } }, { url: "https://tty" })).terminal.href, "https://tty");
  } finally {
    setAgentDefinitionsForTests([
      { agentType: "opencode", adapter: "opencode", interactive: { web: true, terminal: true } },
      { agentType: "claude", interactive: { terminal: true } },
      { agentType: "codex", interactive: { terminal: true } },
    ]);
  }
});

test("AgentHive sign-in URLs have no password button or username", async () => {
  const { connectionItems } = await import("./connections.js");
  const agent = instance({
    agentType: "claude",
    capabilities: { terminal: { tty: { auth: "agenthive" } }, browser: { web: { auth: "agenthive" } } },
  }, { terminalEnabled: true, url: "https://tty", browserUrl: "https://browser" });
  assert.deepEqual(passwordButtons(agent), []);
  assert.deepEqual(connectionItems(agent).map(({ username, passwordKey, signIn }) => ({ username, passwordKey, signIn })), [
    { username: null, passwordKey: null, signIn: true },
    { username: null, passwordKey: null, signIn: true },
  ]);
});

test("new external built-in URLs get the configured protection default", () => {
  const original = { terminal: { tty: { external: true } }, browser: { web: { external: false } } };
  const catalog = [{ id: "terminal", settings: [{ key: "tty", type: "surface", authModes: ["password", "agenthive"] }] }, { id: "browser", settings: [{ key: "web", type: "surface", authModes: ["password", "agenthive"] }] }];
  const protectedCaps = withDefaultSurfaceAuth(original, catalog, "agenthive", true);
  assert.equal(protectedCaps.terminal.tty.auth, "agenthive");
  assert.equal(protectedCaps.browser.web.auth, undefined);
  assert.equal(original.terminal.tty.auth, undefined);
  const fallback = withDefaultSurfaceAuth({ browser: { web: { external: true } } }, catalog, "agenthive", false);
  assert.equal(fallback.browser.web.auth, "password");
});

test("new extension surface URLs get defaults only when sign-in is declared", () => {
  const catalog = [
    { id: "web-share", settings: [{ key: "share", type: "surface", authModes: ["password", "agenthive"] }] },
    { id: "custom", settings: [{ key: "page", type: "surface" }] },
  ];
  const got = withDefaultSurfaceAuth({ "web-share": { share: { external: true } }, custom: { page: { external: true } } }, catalog, "agenthive", true);
  assert.equal(got["web-share"].share.auth, "agenthive");
  assert.equal(got.custom.page.auth, undefined);
});

test("unsupported surface exposure does not add an auth mode", () => {
  assert.deepEqual(surfaceValueOnExposure({}, true, false, "agenthive", true), { external: true });
  assert.deepEqual(surfaceValueOnExposure({}, true, true, "agenthive", true), { external: true, auth: "agenthive" });
});

test("unavailable sign-in keeps the stored selection visible and permits switching to Password", () => {
  assert.deepEqual(surfaceAuthSelectState({ auth: "agenthive" }, false, "Authentication is disabled."), {
    value: "agenthive",
    agentHiveDisabled: true,
    hint: "Authentication is disabled.",
    showPassword: false,
  });
  // A URL in Password mode says why sign-in can't be chosen, and keeps its
  // password field.
  assert.deepEqual(surfaceAuthSelectState({ auth: "password" }, false, "Authentication is disabled."), {
    value: "password",
    agentHiveDisabled: true,
    hint: "Authentication is disabled.",
    showPassword: true,
  });
  assert.equal(surfaceAuthSelectState({}, true).agentHiveDisabled, false);
  assert.match(surfaceAuthSelectState({}, true).hint, /Scripts need Password mode/);
});

test("protected surface issue labels use Terminal and Browser", () => {
  assert.equal(surfaceAuthIssueLabel({ capability: "terminal", key: "tty" }), "Terminal");
  assert.equal(surfaceAuthIssueLabel({ capability: "browser", key: "web" }), "Browser");
  assert.equal(surfaceAuthIssueLabel({ capability: "agent", key: "web-ui" }), "opencode web UI");
  assert.equal(surfaceAuthIssueLabel({ capability: "web-share", key: "share" }, { surfaceUrls: [{ capability: "web-share", key: "share", label: "Web share" }] }), "Web share");
});
