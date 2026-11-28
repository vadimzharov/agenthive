import { test } from "node:test";
import assert from "node:assert/strict";
import { passwordButtons, SURFACE_AUTH } from "./surfaceAuth.js";

const instance = (spec, extra = {}) => ({ spec, ...extra });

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

test("IDE uses its separate password and states that it has no username", () => {
  assert.deepEqual(passwordButtons(instance({ agentType: "codex" }, { codeServerUrl: "https://ide" })), [
    { label: "Copy IDE password", passwordKey: "codeServerPassword", usernames: [null] },
  ]);
});

test("browser and IDE never use the server password", () => {
  assert.notEqual(SURFACE_AUTH.browser.passwordKey, "serverPassword");
  assert.notEqual(SURFACE_AUTH.ide.passwordKey, "serverPassword");
});

test("button labels are unique for an instance", () => {
  const buttons = passwordButtons(instance(
    { agentType: "opencode", opencodeTerminalEnabled: true },
    { terminalEnabled: true, opencodeTerminalUrl: "https://tty", url: "https://ui", browserUrl: "https://browser", codeServerUrl: "https://ide" },
  ));
  assert.equal(new Set(buttons.map(({ label }) => label)).size, buttons.length);
});
