import { test, beforeEach } from "node:test";
import assert from "node:assert/strict";
import { instanceActions, instanceConditions, isRestoreOnHold } from "./instanceActions.js";
import { setAgentDefinitionsForTests } from "./agentDefinitions.js";

beforeEach(() => {
  setAgentDefinitionsForTests([
    { agentType: "opencode", interactive: { web: true } },
    { agentType: "claude", interactive: { terminal: true } },
  ]);
});

function inst(phase, spec = {}) {
  return { phase, spec: { mode: "persistent", ...spec } };
}

test("Running agent: saveConfig on, podTabs on, stopStartAction=stop", () => {
  assert.deepStrictEqual(instanceActions(inst("Running")), {
    saveConfigEnabled: true,
    podTabsEnabled: true,
    stopStartAction: "stop",
    processRestartEnabled: false,
  });
});

test("Stopped agent: saveConfig off, podTabs off, stopStartAction=start", () => {
  assert.deepStrictEqual(instanceActions(inst("Stopped", { stopped: true })), {
    saveConfigEnabled: false,
    podTabsEnabled: false,
    stopStartAction: "start",
    processRestartEnabled: false,
  });
});

test("Stopping: saveConfig on, podTabs off, stopStartAction=null", () => {
  assert.deepStrictEqual(instanceActions(inst("Stopping")), {
    saveConfigEnabled: true,
    podTabsEnabled: false,
    stopStartAction: null,
    processRestartEnabled: false,
  });
});

test("Starting: saveConfig on, podTabs on, stopStartAction=null", () => {
  assert.deepStrictEqual(instanceActions(inst("Starting")), {
    saveConfigEnabled: true,
    podTabsEnabled: true,
    stopStartAction: null,
    processRestartEnabled: false,
  });
});

test("Deleting: saveConfig on, podTabs on, stopStartAction=null", () => {
  assert.deepStrictEqual(instanceActions(inst("Deleting")), {
    saveConfigEnabled: true,
    podTabsEnabled: true,
    stopStartAction: null,
    processRestartEnabled: false,
  });
});

test("Provisioning: saveConfig on, podTabs on, stopStartAction=null", () => {
  assert.deepStrictEqual(instanceActions(inst("Provisioning")), {
    saveConfigEnabled: true,
    podTabsEnabled: true,
    stopStartAction: null,
    processRestartEnabled: false,
  });
});

test("Task mode: stopStartAction=null regardless of phase", () => {
  assert.deepStrictEqual(instanceActions({ phase: "Running", spec: { mode: "task" } }), {
    saveConfigEnabled: true,
    podTabsEnabled: true,
    stopStartAction: null,
    processRestartEnabled: false,
  });
});

test("null instance returns safe defaults", () => {
  assert.deepStrictEqual(instanceActions(null), {
    saveConfigEnabled: true,
    podTabsEnabled: true,
    stopStartAction: null,
    processRestartEnabled: false,
  });
});

// Process restart (#1018)
test("processRestartEnabled: web agent running", () => {
  assert.equal(instanceActions({ phase: "Running", spec: { mode: "persistent", agentType: "opencode" } }).processRestartEnabled, true);
});

test("processRestartEnabled: stopped agent", () => {
  assert.equal(instanceActions({ phase: "Running", spec: { mode: "persistent", agentType: "opencode", stopped: true } }).processRestartEnabled, false);
});

test("processRestartEnabled: task mode", () => {
  assert.equal(instanceActions({ phase: "Running", spec: { mode: "task", agentType: "opencode" } }).processRestartEnabled, false);
});

test("processRestartEnabled: terminal agent (claude)", () => {
  assert.equal(instanceActions({ phase: "Running", spec: { mode: "persistent", agentType: "claude" } }).processRestartEnabled, false);
});

test("processRestartEnabled: provisioning", () => {
  assert.equal(instanceActions({ phase: "Provisioning", spec: { mode: "persistent", agentType: "opencode" } }).processRestartEnabled, false);
});

test("processRestartEnabled: restart pending", () => {
  assert.equal(instanceActions({ phase: "Running", spec: { mode: "persistent", agentType: "opencode" }, restartPending: true }).processRestartEnabled, false);
});

test("BackingUp: no stop/start, no pod tabs, no process restart", () => {
  const actions = instanceActions(inst("BackingUp"));
  assert.equal(actions.stopStartAction, null);
  assert.equal(actions.podTabsEnabled, false);
  assert.equal(actions.processRestartEnabled, false);
});

test("Restoring: no stop/start, no pod tabs, no process restart", () => {
  const actions = instanceActions(inst("Restoring"));
  assert.equal(actions.stopStartAction, null);
  assert.equal(actions.podTabsEnabled, false);
  assert.equal(actions.processRestartEnabled, false);
});

test("NotDeployed: start, also for a stopped or task agent; nothing else", () => {
  for (const spec of [{ mode: "persistent", agentType: "opencode", stopped: true }, { mode: "task", agentType: "opencode" }]) {
    const actions = instanceActions({ phase: "NotDeployed", spec });
    assert.equal(actions.stopStartAction, "start");
    assert.equal(actions.podTabsEnabled, false);
    assert.equal(actions.processRestartEnabled, false);
    assert.equal(actions.saveConfigEnabled, false);
  }
});

test("restore condition states are recognized only when active", () => {
  const instance = {
    phase: "Restoring",
    conditions: [
      { type: "SettingsMayBeOutOfDate", status: "True", message: "Settings changed" },
      { type: "Restored", status: "False", message: "Waiting for review" },
    ],
  };
  assert.equal(isRestoreOnHold(instance), true);
  assert.equal(instanceConditions(instance).settingsOutOfDate.message, "Settings changed");
  assert.equal(instanceConditions(instance).restoreOnHold.message, "Waiting for review");
  assert.equal(isRestoreOnHold({ ...instance, phase: "Running" }), false);
  assert.equal(instanceConditions({ ...instance, phase: "Running" }).restoreOnHold, null);
  assert.equal(isRestoreOnHold({ phase: "Restoring", conditions: [{ type: "Restored", status: "True" }] }), false);
});
