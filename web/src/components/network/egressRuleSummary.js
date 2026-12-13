const PRIVATE_RANGES = ["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "169.254.0.0/16", "100.64.0.0/10", "fc00::/7"];

function portLabel(ports = []) {
  if (!ports.length) return "all ports";
  return ports.map(({ protocol, port, endPort }) => `${protocol || "TCP"} ${port}${endPort ? `-${endPort}` : ""}`).join(", ");
}

export function selectorLabel(selector, every, one) {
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

// Host name example for the "Host name example" button.
export function hostExample() {
  return {
    names: ["api.github.com", "*.githubusercontent.com"],
    ports: [{ protocol: "TCP", port: 443 }],
  };
}

// summarizeHosts returns one summary line per host group, each line
// listing the host names and the ports.  Each line carries the
// "(host name, Cilium)" marker so the table and picker can identify
// host-name rules.
export function summarizeHosts(hosts = []) {
  return hosts.flatMap(({ names, ports }) => {
    if (!names?.length) return [];
    const portsLabel = portLabel(ports);
    return [`→ ${names.join(", ")} (host name, Cilium) · ${portsLabel}`];
  });
}

// Host name validation (client-side). Returns an error string, or "" when
// the name is valid. Mirrors the server's pattern (#887): lowercase DNS
// labels, optionally one leading "*." that matches exactly one label. The
// server only warns (on save) about very broad wildcards such as "*.com".
const LABEL = "[a-z0-9]([-a-z0-9]*[a-z0-9])?";
const HOST_RE = new RegExp(`^(\\*\\.)?(${LABEL}\\.)*${LABEL}$`);

export function validateHostName(name) {
  if (typeof name !== "string" || !name) return "Enter a host name.";
  if (/^\d+(\.\d+){3}$/.test(name) || name.includes(":")) {
    return "IP addresses aren't host names: use an IP range rule instead.";
  }
  if (name.includes("*") && (!name.startsWith("*.") || name.indexOf("*", 1) !== -1)) {
    return "A wildcard must be one leading *. (for example *.example.com).";
  }
  if (!HOST_RE.test(name)) {
    return "Use lowercase letters, digits, hyphens and dots (no leading, trailing or double dots).";
  }
  return "";
}

function validatePort(port) {
  if (port?.endPort != null) return "Host rules take single ports, not ranges.";
  const n = port?.port;
  if (!Number.isInteger(n) || n < 1 || n > 65535) return "Ports must be numbers from 1 to 65535.";
  if (port.protocol && !["TCP", "UDP", "SCTP"].includes(port.protocol)) return "Protocol must be TCP, UDP or SCTP.";
  return "";
}

// validateHostsGroup checks a single host group against the limits and
// returns [{name, error}] for invalid entries, or [] when valid.
const MAX_GROUPS = 16;
const MAX_NAMES_PER_GROUP = 32;
const MAX_TOTAL_NAMES = 128;
const MAX_PORTS_PER_GROUP = 32;

export function validateHostsLimits(hosts) {
  if (!Array.isArray(hosts)) return [];
  const errors = [];
  if (hosts.length > MAX_GROUPS) {
    errors.push(`Maximum ${MAX_GROUPS} host groups allowed.`);
  }
  let totalNames = 0;
  for (const group of hosts) {
    const names = group.names || [];
    const ports = group.ports || [];
    if (names.length > MAX_NAMES_PER_GROUP) {
      errors.push(`Maximum ${MAX_NAMES_PER_GROUP} names per group.`);
    }
    if (ports.length > MAX_PORTS_PER_GROUP) {
      errors.push(`Maximum ${MAX_PORTS_PER_GROUP} ports per group.`);
    }
    for (const name of names) {
      const err = validateHostName(name);
      if (err) errors.push(`"${name}": ${err}`);
    }
    for (const port of ports) {
      const err = validatePort(port);
      if (err) errors.push(err);
    }
    totalNames += names.length;
  }
  if (totalNames > MAX_TOTAL_NAMES) {
    errors.push(`Maximum ${MAX_TOTAL_NAMES} host names across all groups.`);
  }
  return errors;
}

export { PRIVATE_RANGES };
