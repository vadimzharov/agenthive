const lineNames = {
  agenthive: "AgentHive", public: "Public hostnames", agents: "Other agents",
  cluster: "Other apps in the cluster", self: "This namespace", others: "Other namespaces",
  internet: "Internet", private: "Private network", metadata: "Cloud metadata service",
  own: "Its own build service, registry, sandbox", kubernetes: "Kubernetes API", dns: "DNS (name lookups)",
};

const stateWords = {
  allowed: "Allowed", partly: "Partly allowed", blocked: "Blocked",
  problem: "Problem", ownerCanAdd: "Owner can add",
};

const reasons = {
  open: "The network policy is open for this destination.",
  presets: "This access comes from the listed egress presets.",
  requirements: "This connection is required by the agent's capabilities.",
  ingress: "Ingress peers in the network settings control this connection.",
  noPeers: "No ingress peer is configured, so public hostnames will stop answering.",
  noPorts: "This agent has no exposed ports to connect to.",
  defaultDeny: "No policy allows this connection.",
  optional: "An optional preset can allow this connection.",
  authNone: "Sign-in is off, so ingress restrictions are not applied.",
  unknown: "The server did not provide an explanation for this rule.",
};

const changeWords = {
  allowed: "This access is already allowed by the current rules.",
  partly: "Add or change a preset or ingress peer to adjust the places and ports.",
  blocked: "Add a preset or ingress peer that allows this connection.",
  problem: "Check the ingress mode and add the required ingress peer.",
  ownerCanAdd: "An agent owner can add one of the optional presets shown here.",
};

export function lineName(id) { return lineNames[id] || "Network connection"; }
export function stateText(state) { return stateWords[state] || "State unavailable"; }
export function lineExplanation(line) { return reasons[line?.reason] || reasons.unknown; }
export function howToChange(line) { return changeWords[line?.state] || "Review the network settings to change this rule."; }

export function linePlaces(line) {
  return (line?.places || []).map((place) => {
    const suffix = place.ports?.length ? `, ${place.ports.join(", ")}` : "";
    return `${place.value}${suffix}`;
  });
}

export function summarySentence(diagram) {
  const outgoing = diagram?.out || [];
  const internet = outgoing.find((line) => line.id === "internet");
  const privateNet = outgoing.find((line) => line.id === "private");
  const cluster = outgoing.find((line) => line.id === "cluster");
  if ([internet, privateNet, cluster].every((line) => line?.state === "allowed")) return "This agent can connect anywhere its cluster network allows.";
  if (internet?.state === "allowed" && privateNet?.state === "blocked" && cluster?.state === "blocked") return "This agent can reach the internet, but not its private network or other apps in the cluster.";
  if (internet?.state === "blocked") return "This agent can’t reach the internet, its private network or other apps in the cluster.";
  if (internet?.state === "partly") return "This agent can reach only a few places on the internet, its private network and other apps in the cluster.";
  return "This diagram shows where this agent can connect under the current rules.";
}
