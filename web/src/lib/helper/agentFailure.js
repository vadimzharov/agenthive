export function agentPageHelperValues(instance, tab, editAvailable, restoreOnHold) {
  return {
    agentType: instance.spec.agentType,
    mode: instance.spec.mode,
    toolsDeliveryMode: instance.toolsDeliveryMode || "copy",
    state: restoreOnHold ? "on-hold" : String(instance.phase || "unknown").replace(/[A-Z]/g, (letter, index) => `${index ? "-" : ""}${letter.toLowerCase()}`),
    tab: tab.startsWith("surface:") ? "extension" : tab,
    capabilities: Object.keys(instance.spec.capabilities || {}).sort(),
    isChild: Boolean(instance.spec.parentId),
    editAvailable,
    restoreOnHold,
  };
}

export function failedAgentHelperValues(instance, failedStep, hint, logLines = "") {
  return {
    agentType: instance?.spec?.agentType || "",
    mode: instance?.spec?.mode || "",
    toolsDeliveryMode: instance?.toolsDeliveryMode || "copy",
    phase: instance?.phase || "",
    failedStep: failedStep || "",
    error: instance?.message || "",
    hint: hint || "",
    logs: logLines || "",
  };
}

export function failedAgentLogTails(details) {
  return (details?.pods || [])
    .flatMap((pod) => pod.containers || [])
    .map((container) => container.logTail || "")
    .filter(Boolean)
    .join("\n")
    .slice(-6000);
}
