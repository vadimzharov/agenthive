import { test } from "node:test";
import assert from "node:assert/strict";
import { passwordButtons, passwordFor, SURFACE_AUTH, surfaceUrls } from "./surfaceAuth.js";
import { setAgentDefinitionsForTests } from "./agentDefinitions.js";

setAgentDefinitionsForTests([
  { agentType: "opencode", adapter: "opencode", interactive: { web: true, terminal: true } },
  { agentType: "claude", interactive: { terminal: true } },
  { agentType: "codex", interactive: { terminal: true } },
]);

const instance = (spec, extra = {}) => ({ spec, ...extra });

test("surface URLs match the Agents table and agent header fields", () => {
  const urls = surfaceUrls(instance(
    { agentType: "opencode", opencodeTerminalEnabled: true },
    { terminalEnabled: true, opencodeTerminalUrl: "https://tty", url: "https://ui", browserUrl: "https://browser", codeServerUrl: "https://ide" },
  ));
  assert.deepEqual(urls, {
    terminal: { href: "https://tty", surface: "tty" },
    webUi: { href: "https://ui", surface: "ui" },
    browser: { href: "https://browser", surface: "browser" },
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
