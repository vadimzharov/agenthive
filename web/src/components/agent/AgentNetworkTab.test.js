import { test } from "node:test";
import assert from "node:assert/strict";
import { formatRequirementTarget, formatPorts, formatRequirement } from "./requirementFormat.js";

// ---- formatRequirementTarget ----

test("formatRequirementTarget: null and undefined", () => {
  assert.strictEqual(formatRequirementTarget(null), "all destinations");
  assert.strictEqual(formatRequirementTarget(undefined), "all destinations");
});

test("formatRequirementTarget: kube-apiserver", () => {
  assert.strictEqual(formatRequirementTarget({ kind: "kube-apiserver" }), "Kubernetes API server");
});

test("formatRequirementTarget: selector with ns and pod", () => {
  assert.strictEqual(
    formatRequirementTarget({ kind: "selector", namespaceSelector: { matchLabels: { "kubernetes.io/metadata.name": "monitoring" } }, podSelector: { matchLabels: { app: "metrics" } } }),
    "namespace monitoring · pods with app=metrics"
  );
});

test("formatRequirementTarget: selector ns only", () => {
  assert.strictEqual(
    formatRequirementTarget({ kind: "selector", namespaceSelector: { matchLabels: { "kubernetes.io/metadata.name": "hive-abc-sandbox" } } }),
    "namespace hive-abc-sandbox"
  );
});

test("formatRequirementTarget: selector pod only", () => {
  assert.strictEqual(
    formatRequirementTarget({ kind: "selector", podSelector: { matchLabels: { app: "coredns" } } }),
    "pods with app=coredns in the agent's namespace"
  );
});

test("formatRequirementTarget: selector empty", () => {
  assert.strictEqual(formatRequirementTarget({ kind: "selector" }), "selected pods");
});

test("formatRequirementTarget: cidr", () => {
  assert.strictEqual(
    formatRequirementTarget({ kind: "cidr", cidr: "10.0.0.0/8" }),
    "IP range 10.0.0.0/8"
  );
});

test("formatRequirementTarget: host", () => {
  assert.strictEqual(
    formatRequirementTarget({ kind: "host", host: "registry.example.com" }),
    "registry.example.com"
  );
});

test("formatRequirementTarget: unknown kind", () => {
  assert.strictEqual(formatRequirementTarget({ kind: "unknown-kind" }), "unknown");
});

// ---- formatPorts ----

test("formatPorts: empty and missing", () => {
  assert.strictEqual(formatPorts([]), "");
  assert.strictEqual(formatPorts(null), "");
  assert.strictEqual(formatPorts(undefined), "");
});

test("formatPorts: single port", () => {
  assert.strictEqual(formatPorts([{ protocol: "TCP", port: 6443 }]), "TCP 6443");
});

test("formatPorts: default protocol", () => {
  assert.strictEqual(formatPorts([{ port: 53 }]), "TCP 53");
});

test("formatPorts: multiple ports", () => {
  assert.strictEqual(
    formatPorts([{ protocol: "UDP", port: 53 }, { protocol: "TCP", port: 53 }]),
    "UDP 53, TCP 53"
  );
});

// ---- formatRequirement ----

test("formatRequirement: kube-apiserver with port", () => {
  const req = {
    capability: "k8s-sandbox",
    workload: "agent",
    target: { kind: "kube-apiserver" },
    ports: [{ protocol: "TCP", port: 6443 }],
  };
  assert.deepStrictEqual(formatRequirement(req), {
    what: "Kubernetes API server · TCP 6443",
    source: "k8s-sandbox",
  });
});

test("formatRequirement: host target", () => {
  const req = {
    capability: "browser",
    workload: "agent",
    target: { kind: "host", host: "cdn.example.com" },
    ports: [{ protocol: "TCP", port: 443 }],
  };
  assert.deepStrictEqual(formatRequirement(req), {
    what: "cdn.example.com · TCP 443",
    source: "browser",
  });
});

test("formatRequirement: selector target without ports", () => {
  const req = {
    capability: "k8s-sandbox",
    workload: "agent",
    target: { kind: "selector", namespaceSelector: { matchLabels: { "kubernetes.io/metadata.name": "monitoring" } }, podSelector: { matchLabels: { app: "prometheus" } } },
    ports: [],
  };
  assert.deepStrictEqual(formatRequirement(req), {
    what: "namespace monitoring · pods with app=prometheus",
    source: "k8s-sandbox",
  });
});

test("formatRequirement: buildkit workload", () => {
  const req = {
    capability: "buildkit",
    workload: "buildkit",
    target: { kind: "cidr", cidr: "0.0.0.0/0" },
    ports: [{ protocol: "TCP", port: 443 }],
  };
  assert.deepStrictEqual(formatRequirement(req), {
    what: "IP range 0.0.0.0/0 · TCP 443",
    source: "buildkit",
  });
});

test("formatRequirement: no ports", () => {
  const req = {
    capability: "k8s-sandbox",
    workload: "agent",
    target: { kind: "kube-apiserver" },
  };
  assert.deepStrictEqual(formatRequirement(req), {
    what: "Kubernetes API server",
    source: "k8s-sandbox",
  });
});

test("formatRequirement: no capability", () => {
  const req = {
    workload: "agent",
    target: { kind: "host", host: "api.example.com" },
    ports: [{ protocol: "TCP", port: 443 }],
  };
  assert.deepStrictEqual(formatRequirement(req), {
    what: "api.example.com · TCP 443",
    source: "",
  });
});
