export function shouldShowNetworkStep(agentEgress, proxyMode) {
  return agentEgress === "restricted" || proxyMode !== "off";
}
