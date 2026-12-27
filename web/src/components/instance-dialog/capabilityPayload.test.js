import { test } from "node:test";
import assert from "node:assert/strict";
import { setAgentDefinitionsForTests } from "../../lib/agentDefinitions.js";
setAgentDefinitionsForTests([
  { agentType: "claude", interactive: { terminal: true } },
  { agentType: "codex", interactive: { terminal: true } },
  { agentType: "opencode", interactive: { web: true } },
]);
import {
  capabilitiesFromInstance,
  capabilityIdsForDisplay,
  createCapabilitiesPayload,
  updateCapabilitiesPayload,
  dropBuiltInCapabilities,
} from "./capabilityPayload.js";

const terminalCap = {
  id: "terminal",
  compatibility: { agentTypes: ["*"], modes: ["persistent"], builtInFor: ["claude", "codex"] },
};
const toolboxCap = {
  id: "toolbox",
  compatibility: { agentTypes: ["*"], modes: ["persistent", "task"] },
};
const catalog = [terminalCap, toolboxCap];

test("capabilityIdsForDisplay returns ids including toolbox", () => {
  assert.deepStrictEqual(
    capabilityIdsForDisplay({ toolbox: { delivery: "copy" }, browser: {} }),
    ["toolbox", "browser"]
  );
});

test("capabilityIdsForDisplay returns empty for null/empty", () => {
  assert.deepStrictEqual(capabilityIdsForDisplay(null), []);
  assert.deepStrictEqual(capabilityIdsForDisplay({}), []);
});

test("capabilitiesFromInstance returns empty for no instance", () => {
  assert.deepStrictEqual(capabilitiesFromInstance(null), {});
  assert.deepStrictEqual(capabilitiesFromInstance({}), {});
  assert.deepStrictEqual(capabilitiesFromInstance({ spec: {} }), {});
});

test("capabilitiesFromInstance filters null entries", () => {
  assert.deepStrictEqual(
    capabilitiesFromInstance({ spec: { capabilities: { browser: {}, terminal: null } } }),
    { browser: {} }
  );
});

test("capabilitiesFromInstance copies settings", () => {
  const inst = { spec: { capabilities: { browser: { web: { external: true, host: "x" } } } } };
  const caps = capabilitiesFromInstance(inst);
  assert.deepStrictEqual(caps.browser.web, { external: true, host: "x" });
  caps.browser.web.external = false;
  assert.strictEqual(inst.spec.capabilities.browser.web.external, true);
});

test("createCapabilitiesPayload sends clean map", () => {
  assert.deepStrictEqual(
    createCapabilitiesPayload({
      browser: { web: { external: true, host: "x" } },
      "code-server": {},
    }),
    {
      browser: { web: { external: true, host: "x" } },
      "code-server": {},
    }
  );
});

test("task-mode create payload omits the unsupported terminal capability", () => {
  assert.deepStrictEqual(
    createCapabilitiesPayload({ toolbox: {}, terminal: {}, browser: {} }, "task"),
    { toolbox: {}, browser: {} }
  );
  assert.deepStrictEqual(
    createCapabilitiesPayload({ toolbox: {}, terminal: {} }, "persistent"),
    { toolbox: {}, terminal: {} }
  );
});

test("createCapabilitiesPayload filters passwordSet and empty password", () => {
  assert.deepStrictEqual(
    createCapabilitiesPayload({
      browser: { web: { external: true, host: "x", passwordSet: true, password: "" } },
    }),
    { browser: { web: { external: true, host: "x" } } }
  );
});

test("createCapabilitiesPayload with new password keeps it", () => {
  assert.deepStrictEqual(
    createCapabilitiesPayload({
      browser: { web: { external: true, password: "secret" } },
    }),
    { browser: { web: { external: true, password: "secret" } } }
  );
});

test("updateCapabilitiesPayload: no-op", () => {
  const baseline = { browser: { web: { external: true, host: "x" } } };
  assert.deepStrictEqual(updateCapabilitiesPayload(baseline, { ...baseline }), {});
});

test("updateCapabilitiesPayload: add new capability", () => {
  const baseline = { browser: {} };
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, { browser: {}, terminal: { tty: { external: false } } }),
    { terminal: { tty: { external: false } } }
  );
});

test("updateCapabilitiesPayload: remove capability", () => {
  assert.deepStrictEqual(
    updateCapabilitiesPayload({ browser: {}, terminal: {} }, { browser: {} }),
    { terminal: null }
  );
});

test("updateCapabilitiesPayload: change setting", () => {
  const baseline = { browser: { web: { external: false, host: "" } } };
  const current = { browser: { web: { external: true, host: "x" } } };
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, current),
    { browser: { web: { external: true, host: "x" } } }
  );
});

test("updateCapabilitiesPayload: surface turned off sends {external:false}", () => {
  const baseline = { browser: { web: { external: true, host: "old" } } };
  const current = { browser: { web: { external: false, host: "old" } } };
  const payload = updateCapabilitiesPayload(baseline, current);
  assert.deepStrictEqual(payload.browser.web, { external: false });
  assert.deepStrictEqual(payload.browser, { web: { external: false } });
});

test("updateCapabilitiesPayload: password omitted when empty", () => {
  const baseline = { browser: { web: { external: true, host: "x", passwordSet: true } } };
  const current = { browser: { web: { external: true, host: "x", passwordSet: true, password: "" } } };
  assert.deepStrictEqual(updateCapabilitiesPayload(baseline, current), {});
});

test("updateCapabilitiesPayload: password sent when newly typed", () => {
  const baseline = { browser: { web: { external: true, host: "x" } } };
  const current = { browser: { web: { external: true, host: "x", password: "new" } } };
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, current),
    { browser: { web: { password: "new" } } }
  );
});

test("updateCapabilitiesPayload: empty baseline and current", () => {
  assert.deepStrictEqual(updateCapabilitiesPayload({}, {}), {});
  assert.deepStrictEqual(updateCapabilitiesPayload(null, {}), {});
  assert.deepStrictEqual(updateCapabilitiesPayload({}, null), {});
});

// --- Toolbox tests (reviewer point 1) ---

test("createCapabilitiesPayload includes toolbox", () => {
  assert.deepStrictEqual(
    createCapabilitiesPayload({ toolbox: { delivery: "copy" }, browser: {} }),
    { toolbox: { delivery: "copy" }, browser: {} }
  );
});

test("updateCapabilitiesPayload: turning toolbox off sends {toolbox: null}", () => {
  const baseline = { toolbox: { delivery: "copy" }, browser: {} };
  const current = { browser: {} };
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, current),
    { toolbox: null }
  );
});

test("updateCapabilitiesPayload: toolbox delivery change sends only delivery", () => {
  const baseline = { toolbox: { delivery: "copy" } };
  const current = { toolbox: { delivery: "image-volume" } };
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, current),
    { toolbox: { delivery: "image-volume" } }
  );
});

test("capabilitiesFromInstance ignores removed toolbox flat fields", () => {
  const inst = { spec: { toolboxDisabled: false, toolsDeliveryMode: "image-volume" } };
  assert.deepStrictEqual(
    capabilitiesFromInstance(inst),
    {}
  );
});

test("capabilitiesFromInstance ignores removed toolbox disabled field", () => {
  const inst = { spec: { toolboxDisabled: true } };
  assert.deepStrictEqual(capabilitiesFromInstance(inst), {});
});

test("capabilitiesFromInstance reads toolbox from capability map", () => {
  const inst = { spec: { capabilities: { toolbox: { delivery: "image-volume" } }, toolboxDisabled: false } };
  assert.deepStrictEqual(
    capabilitiesFromInstance(inst),
    { toolbox: { delivery: "image-volume" } }
  );
});

test("capabilitiesFromInstance backfills missing toolbox delivery from resolved instance mode", () => {
  const instance = {
    toolsDeliveryMode: "image-volume",
    spec: { capabilities: { toolbox: {} } },
  };
  const baseline = capabilitiesFromInstance(instance);
  assert.deepStrictEqual(baseline, { toolbox: { delivery: "image-volume" } });
  assert.deepStrictEqual(updateCapabilitiesPayload(baseline, { toolbox: { delivery: "image-volume" } }, "opencode"), {});
  assert.deepStrictEqual(updateCapabilitiesPayload(baseline, { toolbox: { delivery: "copy" } }, "opencode"), {
    toolbox: { delivery: "copy" },
  });
});

// --- dropBuiltInCapabilities tests (reviewer point) ---

test("dropBuiltInCapabilities keeps terminal for codex (now accepted)", () => {
  assert.deepStrictEqual(
    dropBuiltInCapabilities({ toolbox: { delivery: "copy" }, terminal: {} }, catalog, "codex"),
    { toolbox: { delivery: "copy" }, terminal: {} }
  );
});

test("dropBuiltInCapabilities keeps terminal for claude (now accepted)", () => {
  assert.deepStrictEqual(
    dropBuiltInCapabilities({ toolbox: { delivery: "copy" }, terminal: {} }, catalog, "claude"),
    { toolbox: { delivery: "copy" }, terminal: {} }
  );
});

test("dropBuiltInCapabilities keeps terminal for opencode", () => {
  assert.deepStrictEqual(
    dropBuiltInCapabilities({ toolbox: { delivery: "copy" }, terminal: {} }, catalog, "opencode"),
    { toolbox: { delivery: "copy" }, terminal: {} }
  );
});

test("dropBuiltInCapabilities keeps unknown capabilities", () => {
  assert.deepStrictEqual(
    dropBuiltInCapabilities({ unknown: { foo: "bar" } }, catalog, "claude"),
    { unknown: { foo: "bar" } }
  );
});

test("dropBuiltInCapabilities handles null selected", () => {
  assert.deepStrictEqual(dropBuiltInCapabilities(null, catalog, "claude"), {});
});

test("createCapabilitiesPayload with dropBuiltInCapabilities keeps terminal for codex", () => {
  const selected = { toolbox: { delivery: "copy" }, terminal: {} };
  const pruned = dropBuiltInCapabilities(selected, catalog, "codex");
  assert.deepStrictEqual(createCapabilitiesPayload(pruned), { toolbox: { delivery: "copy" }, terminal: {} });
});

// --- updateCapabilitiesPayload includes terminal for all agents ---

test("updateCapabilitiesPayload includes terminal changes for claude", () => {
  const baseline = { terminal: { tty: { external: false } } };
  const current = { terminal: { tty: { external: true, host: "x" } } };
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, current, "claude"),
    { terminal: { tty: { external: true, host: "x" } } }
  );
});

test("updateCapabilitiesPayload includes terminal removal for codex", () => {
  const baseline = { terminal: { tty: { external: false } } };
  const current = {};
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, current, "codex"),
    { terminal: null }
  );
});

test("updateCapabilitiesPayload includes terminal changes for opencode", () => {
  const baseline = { terminal: { tty: { external: false } } };
  const current = { terminal: { tty: { external: true, host: "x" } } };
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, current, "opencode"),
    { terminal: { tty: { external: true, host: "x" } } }
  );
});

// --- capabilitiesFromInstance backfills terminal for claude/codex ---

test("capabilitiesFromInstance backfills terminal from ingressHost for claude", () => {
  const inst = { spec: { agentType: "claude", ingressHost: "ui.example.com" } };
  assert.deepStrictEqual(
    capabilitiesFromInstance(inst),
    { terminal: { tty: { external: true, host: "ui.example.com" } } }
  );
});

test("capabilitiesFromInstance backfills terminal from ingressHost for codex", () => {
  const inst = { spec: { agentType: "codex", ingressHost: "ui.example.com" } };
  assert.deepStrictEqual(
    capabilitiesFromInstance(inst),
    { terminal: { tty: { external: true, host: "ui.example.com" } } }
  );
});

test("capabilitiesFromInstance does not backfill terminal for opencode", () => {
  const inst = { spec: { agentType: "opencode", ingressHost: "ui.example.com" } };
  assert.deepStrictEqual(capabilitiesFromInstance(inst), {});
});

test("capabilitiesFromInstance backfills terminal with no host for claude", () => {
  const inst = { spec: { agentType: "claude", ingressHost: "" } };
  assert.deepStrictEqual(
    capabilitiesFromInstance(inst),
    { terminal: { tty: { external: false } } }
  );
});
