// Requirement formatting helpers for the agent Network tab.

import { selectorLabel } from "../network/egressRuleSummary.js";

// Format a single requirement target into a readable string.
export function formatRequirementTarget(target) {
  if (!target) return "all destinations";
  if (target.kind === "kube-apiserver") return "Kubernetes API server";
  if (target.kind === "selector") {
    const ns = selectorLabel(target.namespaceSelector, "every namespace", "namespace");
    const pod = selectorLabel(target.podSelector, "every pod", "pod");
    if (ns && pod) return `${ns} · ${pod}`;
    if (ns) return ns;
    if (pod) return `${pod} in the agent's namespace`;
    return "selected pods";
  }
  if (target.kind === "cidr") return `IP range ${target.cidr}`;
  if (target.kind === "host") return target.host;
  return "unknown";
}

// Format ports array into a readable string like "TCP 6443".
export function formatPorts(ports) {
  if (!ports?.length) return "";
  return ports.map((p) => `${p.protocol || "TCP"} ${p.port}`).join(", ");
}

// Format a full requirement into { what, source } for a RuleRow.
export function formatRequirement(req) {
  const target = formatRequirementTarget(req.target);
  const ports = formatPorts(req.ports);
  const what = `${target}${ports ? ` · ${ports}` : ""}`;
  const source = req.capability || "";
  return { what, source };
}
