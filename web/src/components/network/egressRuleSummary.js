const PRIVATE_RANGES = ["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "169.254.0.0/16", "100.64.0.0/10", "fc00::/7"];

function portLabel(ports = []) {
  if (!ports.length) return "all ports";
  return ports.map(({ protocol, port, endPort }) => `${protocol || "TCP"} ${port}${endPort ? `-${endPort}` : ""}`).join(", ");
}

export function egressRuleSummary(rule = {}) {
  const peer = rule.to?.[0] || {};
  let target = "all destinations";
  if (peer.ipBlock) {
    const except = peer.ipBlock.except || [];
    target = `IP range ${peer.ipBlock.cidr}${except.length ? `, except ${except.length} private ranges` : ""}`;
  } else if (peer.namespaceSelector || peer.podSelector) {
    const labels = peer.namespaceSelector?.matchLabels || {};
    const namespace = labels["kubernetes.io/metadata.name"] || Object.entries(labels)[0]?.[1] || "selected namespaces";
    target = `namespace ${namespace}`;
    const podLabels = peer.podSelector?.matchLabels || {};
    if (Object.keys(podLabels).length) target += ` · pods ${Object.entries(podLabels).map(([k, v]) => `${k}=${v}`).join(", ")}`;
  }
  return `→ ${target} · ${portLabel(rule.ports)}`;
}

export function summarizeEgressRules(rules = []) {
  return rules.map(egressRuleSummary);
}

export function ruleExamples() {
  return {
    "IP range": { to: [{ ipBlock: { cidr: "203.0.113.0/24" } }] },
    "Namespace": { to: [{ namespaceSelector: { matchLabels: { "kubernetes.io/metadata.name": "litellm" } } }], ports: [{ protocol: "TCP", port: 4000 }] },
    "Namespace + pods": { to: [{ namespaceSelector: { matchLabels: { "kubernetes.io/metadata.name": "monitoring" } }, podSelector: { matchLabels: { app: "metrics" } } }], ports: [{ protocol: "TCP", port: 9090 }] },
  };
}

export { PRIVATE_RANGES };
