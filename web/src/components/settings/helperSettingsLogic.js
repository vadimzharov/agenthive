const BUILT_IN_TYPES = new Set(["claude", "codex", "opencode", "pi"]);

export function eligibleHelperAgents(instances) {
  return (instances || []).filter(({ spec }) => {
    if (!spec || !BUILT_IN_TYPES.has(spec.agentType) || spec.mode === "task") return false;
    const capabilities = spec.capabilities || {};
    return capabilities["agenthive-docs"] != null && capabilities["agenthive-access"] == null && !spec.k8sSandboxEnabled;
  });
}

export function helperCandidateReason({ spec } = {}) {
  const capabilities = spec?.capabilities || {};
  if (capabilities["agenthive-access"] != null) return "has AgentHive access";
  if (spec?.k8sSandboxEnabled) return "has a Kubernetes sandbox";
  if (capabilities["agenthive-docs"] == null) return "missing AgentHive docs capability";
  return "";
}

export function helperReasonSentence(reason) {
  return ({
    agent_not_found: "The selected agent no longer exists.",
    unsupported_agent_type: "This agent type cannot be used as a helper.",
    not_persistent: "This is a task agent, not a persistent agent.",
    agenthive_docs_required: "The agent needs the AgentHive docs capability.",
    agenthive_access_enabled: "The agent has AgentHive access, so a question could make it change other agents.",
    kubernetes_sandbox_enabled: "The agent has a Kubernetes sandbox, so a question could make it change a cluster.",
  })[reason] || "This agent cannot be used as a helper.";
}
