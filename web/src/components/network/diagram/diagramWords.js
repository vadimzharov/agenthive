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
  open: "The policy allows all connections for this destination.",
  policy: "This access is allowed by the network policies applied to this workload.",
  presets: "The selected egress presets allow the listed destinations.",
  "optional-preset": "An optional preset can add this access for an agent.",
  "private-ranges": "The configured ranges include private network addresses.",
  "pod-cidr": "An IP range overlaps the cluster's pod address ranges.",
  "cilium-entity": "Cilium allows this destination through the selected network entity.",
  "build-ingress": "Build workloads accept connections only from the agent on their build port.",
  buildkit: "The BuildKit policy allows the agent namespace on TCP 1234.",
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
    const except = place.except?.length ? `, except ${place.except.length} ${place.except.length === 1 ? "range" : "ranges"}` : "";
    return `${place.value}${except}${suffix}`;
  });
}

export function summarySentence(diagram, subject = "This agent") {
  const outgoing = diagram?.out || [];
  const labels = { internet: "the internet", private: "the private network", cluster: "other apps in the cluster" };
  const descriptions = { allowed: "can reach", partly: "can partly reach", blocked: "can’t reach", ownerCanAdd: "can reach if its owner adds an optional preset for", problem: "has a network problem with" };
  const phrases = ["internet", "private", "cluster"].map((id) => {
    const line = outgoing.find((candidate) => candidate.id === id);
    return line ? `${descriptions[line.state] || "has an unknown rule for"} ${labels[id]}` : `${labels[id]} status is unavailable`;
  });
  const ingressProblem = (diagram?.in || []).some((line) => line.id === "public" && line.state === "problem");
  return `${subject} ${phrases.join(", and ")}.${ingressProblem ? " Public hostnames will stop answering because no ingress peer is set." : ""}`;
}
