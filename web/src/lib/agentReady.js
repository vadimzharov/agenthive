export function agentReadyState(instance) {
  if (instance.phase === "Succeeded" || instance.phase === "Failed") {
    return {
      ready: false,
      message: "This task has finished -- its container is no longer running, so there's nothing to open a shell into.",
    };
  }
  if (instance.agentReady) return { ready: true, message: "" };
  return {
    ready: false,
    message: `The agent isn't ready yet (${instance.phase}${instance.message ? ` — ${instance.message}` : ""}). This tab will load once the agent's pod is ready.`,
  };
}
