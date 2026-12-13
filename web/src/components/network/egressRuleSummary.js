const PRIVATE_RANGES = ["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "169.254.0.0/16", "100.64.0.0/10", "fc00::/7"];

function portLabel(ports = []) {
  if (!ports.length) return "all ports";
  return ports.map(({ protocol, port, endPort }) => `${protocol || "TCP"} ${port}${endPort ? `-${endPort}` : ""}`).join(", ");
}

function selectorLabel(selector, every, one) {
  if (!selector) return null;
  const labels = selector.matchLabels || {};
  const expressions = selector.matchExpressions || [];
  if (!Object.keys(labels).length && !expressions.length) return every;
  if (labels["kubernetes.io/metadata.name"] && Object.keys(labels).length === 1 && !expressions.length) {
    return `${one} ${labels["kubernetes.io/metadata.name"]}`;
  }
  const parts = Object.entries(labels).map(([k, v]) => `${k}=${v}`);
  expressions.forEach(({ key, operator, values = [] }) => parts.push(`${key} ${operator}${values.length ? ` ${values.join(",")}` : ""}`));
  return `${one}s with ${parts.join(", ")}`;
}

function peerTarget(peer = {}) {
  if (peer.ipBlock) {
    const except = peer.ipBlock.except || [];
    return `IP range ${peer.ipBlock.cidr}${except.length ? `, except ${except.length} private ranges` : ""}`;
  }
  const namespaces = selectorLabel(peer.namespaceSelector, "every namespace", "namespace");
  const pods = selectorLabel(peer.podSelector, "every pod", "pod");
  if (namespaces && pods) return pods === "every pod" ? namespaces : `${namespaces} · ${pods}`;
  if (namespaces) return namespaces;
  if (pods) return `${pods} in the agent's namespace`;
  return "all destinations";
}

// egressRuleLines returns one summary line per destination of a rule.
export function egressRuleLines(rule = {}) {
  const peers = rule.to?.length ? rule.to : [{}];
  return peers.map((peer) => `→ ${peerTarget(peer)} · ${portLabel(rule.ports)}`);
}

export function egressRuleSummary(rule = {}) {
  return egressRuleLines(rule).join("\n");
}

export function summarizeEgressRules(rules = []) {
  return rules.flatMap(egressRuleLines);
}

export function ruleExamples() {
  return {
    "IP range": { to: [{ ipBlock: { cidr: "203.0.113.0/24" } }] },
    "Namespace": { to: [{ namespaceSelector: { matchLabels: { "kubernetes.io/metadata.name": "litellm" } } }], ports: [{ protocol: "TCP", port: 4000 }] },
    "Namespace + pods": { to: [{ namespaceSelector: { matchLabels: { "kubernetes.io/metadata.name": "monitoring" } }, podSelector: { matchLabels: { app: "metrics" } } }], ports: [{ protocol: "TCP", port: 9090 }] },
  };
}

export { PRIVATE_RANGES };
