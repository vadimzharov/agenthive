export function failedAgentHelperValues(instance, failedStep, hint, logLines = "") {
  return {
    agentType: instance?.spec?.agentType || "",
    mode: instance?.spec?.mode || "",
    phase: instance?.phase || "",
    failedStep: failedStep || "",
    error: instance?.message || "",
    hint: hint || "",
    logs: logLines || "",
  };
}

export function failedWorkloadLogTails(details) {
  return (details?.pods || [])
    .filter((pod) => pod.workload)
    .flatMap((pod) => pod.containers || [])
    .map((container) => container.logTail || "")
    .filter(Boolean)
    .join("\n")
    .slice(-6000);
}
