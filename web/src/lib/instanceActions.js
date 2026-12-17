import { cachedDefinition } from "./agentDefinitions.js";

const STOP_UNAVAILABLE_PHASES = new Set(["Deleting", "Provisioning", "Stopping", "Starting", "BackingUp", "Restoring"]);
const POD_UNAVAILABLE_PHASES = new Set(["Stopped", "Stopping", "BackingUp", "Restoring", "NotDeployed"]);

export function isRestoreOnHold(instance) {
  return instance?.phase === "Restoring" && !!instanceConditions(instance).restoreOnHold;
}

export function instanceConditions(instance) {
  const conditions = instance?.conditions || [];
  return {
    settingsOutOfDate: conditions.find((condition) => condition.type === "SettingsMayBeOutOfDate" && condition.status === "True") || null,
    restoreOnHold: instance?.phase === "Restoring" ? conditions.find((condition) => condition.type === "Restored" && condition.status === "False") || null : null,
  };
}

export function instanceActions(instance) {
  const stopped = instance?.spec?.stopped === true;
  const phase = instance?.phase;
  const mode = instance?.spec?.mode;
  const agentType = instance?.spec?.agentType;
  const isWeb = cachedDefinition(agentType)?.interactive?.web === true;
  const notDeployed = phase === "NotDeployed";
  return {
    saveConfigEnabled: !stopped && !notDeployed,
    podTabsEnabled: !stopped && !POD_UNAVAILABLE_PHASES.has(phase),
    // Restored from a backup without its namespace: Start creates it
    // again, for task agents too (#994).
    stopStartAction: notDeployed
      ? "start"
      : instance == null || mode === "task" || STOP_UNAVAILABLE_PHASES.has(phase)
      ? null
      : stopped
        ? "start"
        : "stop",
    processRestartEnabled:
      !stopped &&
      !notDeployed &&
      mode !== "task" &&
      !STOP_UNAVAILABLE_PHASES.has(phase) &&
      isWeb &&
      !instance?.restartPending,
  };
}
