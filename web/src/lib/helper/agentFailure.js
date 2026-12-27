export function failedAgentHelperValues(instance, failedStep, hint, logLines = "") {
  return {
    agentType: instance?.spec?.agentType || "",
    mode: instance?.spec?.mode || "",
    toolsDeliveryMode: instance?.spec?.toolsDeliveryMode || "copy",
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
