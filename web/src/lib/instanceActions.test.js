import { test } from "node:test";
import assert from "node:assert/strict";
import { instanceActions, restartPromptForSavedEdit } from "./instanceActions.js";

function inst(phase, spec = {}) {
  return { phase, spec: { mode: "persistent", ...spec } };
}

test("Running agent: saveConfig on, podTabs on, stopStartAction=stop", () => {
  assert.deepStrictEqual(instanceActions(inst("Running")), {
    saveConfigEnabled: true,
    podTabsEnabled: true,
    stopStartAction: "stop",
  });
});

test("Stopped agent: saveConfig off, podTabs off, stopStartAction=start", () => {
  assert.deepStrictEqual(instanceActions(inst("Stopped", { stopped: true })), {
    saveConfigEnabled: false,
    podTabsEnabled: false,
    stopStartAction: "start",
  });
});

test("Stopping: saveConfig on, podTabs off, stopStartAction=null", () => {
  assert.deepStrictEqual(instanceActions(inst("Stopping")), {
    saveConfigEnabled: true,
    podTabsEnabled: false,
    stopStartAction: null,
  });
});

test("Starting: saveConfig on, podTabs on, stopStartAction=null", () => {
  assert.deepStrictEqual(instanceActions(inst("Starting")), {
    saveConfigEnabled: true,
    podTabsEnabled: true,
    stopStartAction: null,
  });
});

test("Deleting: saveConfig on, podTabs on, stopStartAction=null", () => {
  assert.deepStrictEqual(instanceActions(inst("Deleting")), {
    saveConfigEnabled: true,
    podTabsEnabled: true,
    stopStartAction: null,
  });
});

test("Provisioning: saveConfig on, podTabs on, stopStartAction=null", () => {
  assert.deepStrictEqual(instanceActions(inst("Provisioning")), {
    saveConfigEnabled: true,
    podTabsEnabled: true,
    stopStartAction: null,
  });
});

test("Task mode: stopStartAction=null regardless of phase", () => {
  assert.deepStrictEqual(instanceActions({ phase: "Running", spec: { mode: "task" } }), {
    saveConfigEnabled: true,
    podTabsEnabled: true,
    stopStartAction: null,
  });
});

test("null instance returns safe defaults", () => {
  assert.deepStrictEqual(instanceActions(null), {
    saveConfigEnabled: true,
    podTabsEnabled: true,
    stopStartAction: null,
  });
});

test("saved persistent edit prompts with the returned current instance only when restart is pending", () => {
  const updated = { ...inst("Running"), restartPending: true, activeTask: { status: "Running", queuedCount: 1 } };
  assert.equal(restartPromptForSavedEdit(updated), updated);
  assert.equal(restartPromptForSavedEdit({ ...updated, restartPending: false }), null);
  assert.equal(restartPromptForSavedEdit({ ...updated, spec: { mode: "task" } }), null);
  assert.equal(restartPromptForSavedEdit(null), null);
});
