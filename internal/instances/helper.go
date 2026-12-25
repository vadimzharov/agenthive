package instances

// HelperAgentReason returns an empty string when spec can run as the question
// helper, or a stable reason code when it cannot.
func HelperAgentReason(spec StoredSpec) string {
	typeName := string(spec.AgentType)
	switch typeName {
	case string(AgentClaude), string(AgentCodex), string(AgentOpenCode), "pi":
	default:
		return "unsupported_agent_type"
	}
	if spec.Mode == "task" {
		return "not_persistent"
	}
	if _, ok := spec.Capabilities["agenthive-docs"]; !ok {
		return "agenthive_docs_required"
	}
	if _, ok := spec.Capabilities["agenthive-access"]; ok {
		return "agenthive_access_enabled"
	}
	if spec.K8sSandboxEnabled {
		return "kubernetes_sandbox_enabled"
	}
	return ""
}
