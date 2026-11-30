const STOP_UNAVAILABLE_PHASES = new Set(["Deleting", "Provisioning", "Stopping", "Starting"]);
const POD_UNAVAILABLE_PHASES = new Set(["Stopped", "Stopping"]);

export function instanceActions(instance) {
  const stopped = instance?.spec?.stopped === true;
  const phase = instance?.phase;
  return {
    saveConfigEnabled: !stopped,
    podTabsEnabled: !stopped && !POD_UNAVAILABLE_PHASES.has(phase),
    stopStartAction: instance == null || instance.spec?.mode === "task" || STOP_UNAVAILABLE_PHASES.has(phase)
      ? null
      : stopped
        ? "start"
        : "stop",
  };
}
