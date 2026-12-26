const lineNames = {
  agenthive: "AgentHive", public: "Public hostnames", agents: "Other agents",
  cluster: "Other apps in the cluster", self: "Same namespace", others: "Other namespaces",
  internet: "Internet", private: "Private network", metadata: "Cloud metadata service",
  own: "Its own build service, registry, sandbox", kubernetes: "Kubernetes API", dns: "DNS (name lookups)",
};

const stateWords = {
  allowed: "Allowed", partly: "Partly allowed", blocked: "Blocked",
  problem: "Problem", ownerCanAdd: "Owner can add",
};

const reasons = {
  open: "The network policy is open for this destination.",
  policy: "The state comes from the policies applied to this namespace.",
  presets: "This access comes from the listed egress presets.",
  "optional-preset": "An optional preset can add this access for an agent.",
  "pod-cidr": "An IP range overlaps the cluster's pod address ranges.",
  "ingress-peers": "The configured ingress peers allow connections from these namespaces.",
  gateway: "The configured Cilium gateway can reach the agent.",
  "no-peers": "No ingress peer is configured.",
  "no-ingress-peer": "No ingress peer is configured, so public hostnames will stop answering.",
  "no-ports": "This agent has no exposed ports to connect to.",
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
export function howToChange(line) {
  if (line?.reason === "no-ports") return "This workload has no exposed ports; there is no inbound connection to enable.";
  if (line?.state === "problem" || line?.reason === "no-ingress-peer") return "Add the namespace of your ingress controller or gateway to Ingress peers.";
  return changeWords[line?.state] || "Review the network settings to change this rule.";
}

export function linePlaces(line) {
  return (line?.places || []).map((place) => {
    const suffix = place.ports?.length ? `, ${place.ports.join(", ")}` : "";
    return `${place.value}${suffix}`;
  });
}

export function summarySentence(diagram, subject = "This agent") {
  const outgoing = diagram?.out || [];
  if ((diagram?.in || []).some((line) => line.id === "public" && line.state === "problem")) return `${subject} can connect anywhere the cluster allows. Public hostnames will stop answering because no ingress peer is set.`;
  const internet = outgoing.find((line) => line.id === "internet");
  const privateNet = outgoing.find((line) => line.id === "private");
  const cluster = outgoing.find((line) => line.id === "cluster");
  const possessive = subject === "New agents" ? "their" : "its";
  if ([internet, privateNet, cluster].every((line) => line?.state === "allowed")) return `${subject} can connect anywhere its cluster network allows.`;
  if (internet?.state === "allowed" && privateNet?.state === "ownerCanAdd" && cluster?.state === "ownerCanAdd") return `${subject} can reach the internet, but not ${possessive} private network or other apps in the cluster.`;
  if (internet?.state === "allowed" && privateNet?.state === "blocked" && cluster?.state === "blocked") return `${subject} can reach the internet, but not its private network or other apps in the cluster.`;
  if (internet?.state === "blocked") return `${subject} can’t reach the internet, its private network or other apps in the cluster.`;
  if (internet?.state === "partly") return `${subject} can reach only a few places on the internet, its private network and other apps in the cluster.`;
  return `This diagram shows where ${subject.toLowerCase()} can connect under the current rules.`;
}
