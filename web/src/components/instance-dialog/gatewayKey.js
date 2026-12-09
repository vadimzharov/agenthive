import { cachedDefinition } from "../../lib/agentDefinitions.js";

export function gatewayCredentialKey(agentType) {
  return cachedDefinition(agentType)?.llm?.keyEnv || "";
}
