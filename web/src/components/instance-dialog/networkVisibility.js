export function shouldShowNetworkStep(agentEgress, proxyAvailable, proxyMode) {
  return agentEgress === "restricted" || (proxyAvailable && proxyMode !== "off");
}
