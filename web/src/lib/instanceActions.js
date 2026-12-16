const STOP_UNAVAILABLE_PHASES = new Set(["Deleting", "Provisioning", "Stopping", "Starting"]);
const POD_UNAVAILABLE_PHASES = new Set(["Stopped", "Stopping"]);

// Process restart (#1018): available for persistent web agents that are
// running, not provisioning, and have no pending restart.
const WEB_AGENTS = new Set(["opencode"]);

export function instanceActions(instance) {
  const stopped = instance?.spec?.stopped === true;
  const phase = instance?.phase;
  const mode = instance?.spec?.mode;
  const agentType = instance?.spec?.agentType;
  const isWeb = WEB_AGENTS.has(agentType);
  return {
    saveConfigEnabled: !stopped,
    podTabsEnabled: !stopped && !POD_UNAVAILABLE_PHASES.has(phase),
    stopStartAction: instance == null || mode === "task" || STOP_UNAVAILABLE_PHASES.has(phase)
      ? null
      : stopped
        ? "start"
        : "stop",
    processRestartEnabled:
      !stopped &&
      mode !== "task" &&
      !STOP_UNAVAILABLE_PHASES.has(phase) &&
      isWeb &&
      !instance?.restartPending,
  };
}
