import { test } from "node:test";
import assert from "node:assert/strict";
import { dropdownMenuItems, primaryAction } from "./rowActions.js";
import { setAgentDefinitionsForTests } from "./agentDefinitions.js";

setAgentDefinitionsForTests([
  { agentType: "opencode", adapter: "opencode", interactive: { web: true, terminal: true }, saveConfig: { enabled: true } },
  { agentType: "claude", interactive: { terminal: true }, saveConfig: { enabled: true } },
  { agentType: "codex", interactive: { terminal: true }, saveConfig: { enabled: true } },
]);

const instance = (spec, phase = "Running", extra = {}) => ({ spec: { mode: "persistent", ...spec }, phase, ...extra });

test("persistent Running agent: runTask, restartAgent, saveConfig, restoreFromBackup, delete", () => {
  const items = dropdownMenuItems(instance({ agentType: "opencode" }), true, false);
  const labels = items.filter((i) => !i.separator).map((i) => i.label);
  assert.deepEqual(labels, ["Run task…", "Restart agent", "Back up…", "Restore from backup…", "Save config", "Save as template…", "Delete"]);
  const nonSep = items.filter((i) => !i.separator);
  assert.equal(nonSep[0].disabled, false);
  assert.equal(nonSep[1].disabled, false);
  assert.equal(nonSep[2].action, "backup");
  assert.equal(nonSep[4].disabled, false);
});

test("task agent: no runTask, no saveConfig", () => {
  const items = dropdownMenuItems({ spec: { agentType: "opencode", mode: "task" }, phase: "Running" }, true, false);
  const labels = items.filter((i) => !i.separator).map((i) => i.label);
  assert.deepEqual(labels, ["Save as template…", "Delete"]);
});

test("Back up is hidden for read-only and task agents, and offered for stopped agents", () => {
  assert.equal(dropdownMenuItems(instance({ agentType: "claude" }), false, false).some((item) => item.action === "backup"), false);
  assert.equal(dropdownMenuItems(instance({ agentType: "claude", stopped: true }, "Stopped"), true, false).some((item) => item.action === "backup"), true);
  assert.equal(dropdownMenuItems(instance({ agentType: "claude", mode: "task" }), true, false).some((item) => item.action === "backup"), false);
});

test("stopped agent: runTask and saveConfig disabled with reasons", () => {
  const items = dropdownMenuItems(instance({ agentType: "opencode", stopped: true }, "Stopped"), true, false);
  const runTask = items.find((i) => i.action === "runTask");
  const saveConfig = items.find((i) => i.action === "saveConfig");
  assert.equal(runTask.disabled, true);
  assert.equal(runTask.disabledReason, "Start the agent to run tasks");
  assert.equal(saveConfig.disabled, true);
  assert.equal(saveConfig.disabledReason, "Start the agent to save its config");
});

test("deletion protection: Delete disabled", () => {
  const items = dropdownMenuItems(instance({ agentType: "opencode", deletionProtection: true }), true, false);
  const deleteItem = items.find((i) => i.action === "delete");
  assert.equal(deleteItem.disabled, true);
  assert.ok(deleteItem.disabledReason);
  assert.ok(deleteItem.destructive);
});

test("showOwners adds Change owner", () => {
  const items = dropdownMenuItems(instance({ agentType: "opencode" }), true, true);
  assert.ok(items.find((i) => i.action === "changeOwner"));
});

test("no showOwners: no Change owner", () => {
  const items = dropdownMenuItems(instance({ agentType: "opencode" }), true, false);
  assert.equal(items.find((i) => i.action === "changeOwner"), undefined);
});

test("agent page menu adds Start/Stop before the row menu with identical remaining items", () => {
  const cases = [
    ["running persistent agent", instance({ agentType: "claude" }), "Stop agent", "stop"],
    ["stopped persistent agent", instance({ agentType: "opencode", stopped: true }, "Stopped"), "Start agent", "start"],
    ["task agent", instance({ agentType: "opencode", mode: "task" }), null, null],
    ["web agent", instance({ agentType: "opencode" }), "Stop agent", "stop"],
  ];
  for (const [name, inst, startStopLabel, startStopAction] of cases) {
    for (const showOwners of [false, true]) {
      const row = dropdownMenuItems(inst, true, showOwners);
      const page = dropdownMenuItems(inst, true, showOwners, { includeStartStop: true });
      const rowActions = row.filter((item) => !item.separator);
      const pageActions = page.filter((item) => !item.separator);
      if (startStopLabel) {
        assert.equal(pageActions[0].label, startStopLabel, `${name}, showOwners=${showOwners}`);
        assert.equal(pageActions[0].action, startStopAction, `${name}, showOwners=${showOwners}`);
        assert.deepEqual(pageActions.slice(1), rowActions, `${name}, showOwners=${showOwners}`);
        assert.equal(page[1].separator, true, `${name}, showOwners=${showOwners}`);
      } else {
        assert.deepEqual(page, row, `${name}, showOwners=${showOwners}`);
      }
      for (const rowItem of rowActions) {
        const pageItem = pageActions.find((item) => item.action === rowItem.action);
        assert.equal(pageItem.disabled, rowItem.disabled, `${name}: ${rowItem.action} disabled`);
        assert.equal(pageItem.disabledReason, rowItem.disabledReason, `${name}: ${rowItem.action} reason`);
      }
    }
  }
});

test("held restore offers only Delete", () => {
  const items = dropdownMenuItems({ spec: { agentType: "opencode", deletionProtection: true }, phase: "Restoring", conditions: [{ type: "Restored", status: "False" }] }, true, true);
  assert.deepEqual(items.map((item) => item.action), ["delete"]);
  assert.equal(items[0].disabled, true);
});

test("NotDeployed task primary action is Start", () => {
  assert.equal(primaryAction({ spec: { agentType: "opencode", mode: "task" }, phase: "NotDeployed" }), "start");
  const menu = dropdownMenuItems({ spec: { agentType: "opencode", mode: "task" }, phase: "NotDeployed" }, true, false, { includeStartStop: true });
  assert.equal(menu[0].label, "Run task again");
});

test("primaryAction: persistent Running → stop", () => {
  assert.equal(primaryAction(instance({ agentType: "opencode" })), "stop");
});

test("primaryAction: persistent Stopped → start", () => {
  assert.equal(primaryAction(instance({ agentType: "opencode", stopped: true }, "Stopped")), "start");
});

test("primaryAction: task → viewOutput", () => {
  assert.equal(primaryAction({ spec: { agentType: "opencode", mode: "task" }, phase: "Running" }), "viewOutput");
});

test("primaryAction: Stopping → null", () => {
  assert.equal(primaryAction(instance({ agentType: "opencode" }, "Stopping")), null);
});

test("primaryAction: Starting → null", () => {
  assert.equal(primaryAction(instance({ agentType: "opencode" }, "Starting")), null);
});

test("restoreFromBackup: excluded for task agents", () => {
  const items = dropdownMenuItems({ spec: { agentType: "opencode", mode: "task" }, phase: "Running" }, true, false);
  assert.equal(items.find((i) => i.action === "restoreFromBackup"), undefined);
});

test("restoreFromBackup: excluded while backing up", () => {
  const items = dropdownMenuItems(instance({ agentType: "opencode" }, "BackingUp"), true, false);
  assert.equal(items.find((i) => i.action === "restoreFromBackup"), undefined);
});

test("restoreFromBackup: excluded while restoring", () => {
  const items = dropdownMenuItems(instance({ agentType: "opencode" }, "Restoring"), true, false);
  assert.equal(items.find((i) => i.action === "restoreFromBackup"), undefined);
});

test("restoreFromBackup: excluded when NotDeployed", () => {
  const items = dropdownMenuItems(instance({ agentType: "opencode" }, "NotDeployed"), true, false);
  assert.equal(items.find((i) => i.action === "restoreFromBackup"), undefined);
});

test("restoreFromBackup: hidden when canEdit is false", () => {
  const items = dropdownMenuItems(instance({ agentType: "opencode" }), false, false);
  assert.equal(items.find((i) => i.action === "restoreFromBackup"), undefined);
});
