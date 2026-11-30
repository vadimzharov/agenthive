export function gatewayCredentialKey(agentType) {
  return agentType === "claude" ? "ANTHROPIC_API_KEY" : "LLM_API_KEY";
}
