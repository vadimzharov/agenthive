import { instanceActions, isRestoreOnHold } from "./instanceActions.js";
import { cachedDefinition } from "./agentDefinitions.js";

// Returns the menu items for the "..." dropdown menu on an instance row.
// Each item: { label, action, disabled, disabledReason, separatorAfter }
export function dropdownMenuItems(inst, canEdit, showOwners, opts = {}) {
  const actions = instanceActions(inst);
  if (isRestoreOnHold(inst)) return [{ label: "Delete", action: "delete", disabled: inst.spec.deletionProtection === true, disabledReason: inst.spec.deletionProtection ? "Turn off deletion protection before deleting this agent" : "", destructive: true }];
  const def = cachedDefinition(inst.spec.agentType);
  const items = [];

  // The agent page includes this action in its menu; table rows keep their
  // dedicated Start/Stop button.
  if (opts.includeStartStop && actions.stopStartAction) {
    const start = actions.stopStartAction === "start";
    items.push({
      label: start && inst.phase === "NotDeployed" && inst.spec.mode === "task" ? "Run task again" : start ? "Start agent" : "Stop agent",
      action: actions.stopStartAction,
      disabled: !canEdit,
      disabledReason: !canEdit ? "You do not have permission to start or stop this agent" : "",
    });
    items.push({ separator: true });
  }

  // Run task (persistent agents only)
  if (inst.spec.mode !== "task") {
    items.push({
      label: "Run task…",
      action: "runTask",
      disabled: !actions.podTabsEnabled,
      disabledReason: !actions.podTabsEnabled ? "Start the agent to run tasks" : "",
    });
  }

  // Restart agent (web agents only, #1018)
  if (actions.processRestartEnabled) {
    items.push({
      label: "Restart agent",
      action: "restartAgent",
      disabled: false,
    });
  }

  // Encrypted agent backup downloads are available for persistent agents.
  if (canEdit && inst.spec.mode === "persistent" && ["Running", "Stopped"].includes(inst.phase)) {
    items.push({ label: "Back up…", action: "backup", disabled: false });
    items.push({ label: "Restore from backup…", action: "restoreFromBackup", disabled: false });
  }

  // Save config
  if (def?.saveConfig?.enabled && inst.spec.mode !== "task") {
    items.push({
      label: "Save config",
      action: "saveConfig",
      disabled: !actions.saveConfigEnabled,
      disabledReason: !actions.saveConfigEnabled ? "Start the agent to save its config" : "",
    });
  }

  // Change owner (admins only)
  if (canEdit) items.push({ label: "Save as template…", action: "saveAsTemplate", disabled: false });
  if (showOwners) {
    items.push({
      label: "Change owner",
      action: "changeOwner",
      disabled: false,
    });
  }

  // Separator before Delete
  items.push({ separator: true });

  // Delete
  items.push({
    label: "Delete",
    action: "delete",
    disabled: inst.spec.deletionProtection === true,
    disabledReason: inst.spec.deletionProtection
      ? "Turn off deletion protection before deleting this agent"
      : "",
    destructive: true,
  });

  return items;
}

// Returns the primary action for the row: "stop", "start", "viewOutput",
// or null (for task agents that aren't running, or during transitions).
export function primaryAction(inst) {
  const actions = instanceActions(inst);
  if (actions.stopStartAction === "start" && inst.phase === "NotDeployed") return "start";
  if (inst.spec.mode === "task") {
    return "viewOutput";
  }
  return actions.stopStartAction || null;
}
