import { test } from "node:test";
import assert from "node:assert/strict";
import {
  egressRuleSummary,
  summarizeEgressRules,
  summarizeHosts,
  ruleExamples,
  hostExample,
  validateHostName,
  validateHostsLimits,
} from "./egressRuleSummary.js";

test("summarizes IP ranges, exceptions, namespace selectors, and ports", () => {
  assert.equal(egressRuleSummary({ to: [{ ipBlock: { cidr: "0.0.0.0/0", except: ["10/8", "172/12"] } }] }), "→ IP range 0.0.0.0/0, except 2 private ranges · all ports");
  assert.equal(egressRuleSummary({ to: [{ namespaceSelector: { matchLabels: { "kubernetes.io/metadata.name": "litellm" } } }], ports: [{ protocol: "TCP", port: 4000 }] }), "→ namespace litellm · TCP 4000");
  assert.equal(summarizeEgressRules([{}]).length, 1);
});

test("examples are valid Kubernetes egress rule structures", () => {
  const examples = ruleExamples();
  assert.deepEqual(Object.keys(examples), ["IP range", "Namespace", "Namespace + pods"]);
  assert.ok(examples["Namespace + pods"].to[0].podSelector);
});

test("one line per destination; empty selectors mean every namespace or pod", () => {
  assert.deepEqual(summarizeEgressRules([{ to: [{ ipBlock: { cidr: "192.0.2.0/24" } }, { namespaceSelector: {} }] }]), [
    "→ IP range 192.0.2.0/24 · all ports",
    "→ every namespace · all ports",
  ]);
  assert.equal(egressRuleSummary({ to: [{ namespaceSelector: { matchLabels: { "kubernetes.io/metadata.name": "gitea" } }, podSelector: { matchLabels: { app: "gitea" } } }], ports: [{ protocol: "TCP", port: 3000 }] }), "→ namespace gitea · pods with app=gitea · TCP 3000");
  assert.equal(egressRuleSummary({ to: [{ podSelector: {} }] }), "→ every pod in the agent's namespace · all ports");
  assert.equal(egressRuleSummary({ ports: [{ protocol: "UDP", port: 53 }] }), "→ all destinations · UDP 53");
});

test("hostExample returns a valid host group", () => {
  const ex = hostExample();
  assert.deepEqual(ex.names, ["api.github.com", "*.githubusercontent.com"]);
  assert.deepEqual(ex.ports, [{ protocol: "TCP", port: 443 }]);
});

test("summarizeHosts produces lines with Cilium marker", () => {
  const hosts = [
    { names: ["github.com", "*.githubusercontent.com"], ports: [{ protocol: "TCP", port: 443 }] },
    { names: ["api.telegram.org"], ports: [{ protocol: "TCP", port: 443 }] },
  ];
  assert.deepEqual(summarizeHosts(hosts), [
    "→ github.com, *.githubusercontent.com (host name, Cilium) · TCP 443",
    "→ api.telegram.org (host name, Cilium) · TCP 443",
  ]);
  assert.deepEqual(summarizeHosts([]), []);
  assert.deepEqual(summarizeHosts([{}]), []);
  assert.deepEqual(summarizeHosts([{ names: ["a.com"] }]), [
    "→ a.com (host name, Cilium) · all ports",
  ]);
});

test("validateHostName accepts exact names and *. wildcards", () => {
  assert.equal(validateHostName("api.github.com"), "");
  assert.equal(validateHostName("*.githubusercontent.com"), "");
  assert.equal(validateHostName("example.com"), "");
  assert.equal(validateHostName("a-b.example.com"), "");
});

test("validateHostName rejects invalid names", () => {
  assert.ok(validateHostName("").includes("Enter"), "empty");
  assert.ok(validateHostName("192.168.1.1").includes("IP"), "IP literal");
  assert.ok(validateHostName("::1").includes("IP"), "IPv6 literal");
  assert.ok(validateHostName("Example.com").includes("lowercase"), "uppercase (server pattern is lowercase)");
  assert.ok(validateHostName("a..b.com").includes("double dots"), "double dots");
  assert.ok(validateHostName("-a.com").includes("lowercase"), "leading hyphen");
  assert.ok(validateHostName("*").includes("wildcard"), "bare *");
  assert.equal(validateHostName("*.com"), "", "single-label *. is valid (the server warns)");
  assert.ok(validateHostName("**.example.com").includes("wildcard"), "**. prefix");
  assert.ok(validateHostName("*.a.*.com").includes("wildcard"), "multiple *");
});

test("validateHostsLimits enforces group, name, and port caps", () => {
  const ok = [{ names: ["a.com"], ports: [{ protocol: "TCP", port: 443 }] }];
  assert.deepEqual(validateHostsLimits(ok), []);

  // Too many groups
  const manyGroups = Array(17).fill(null).map((_, i) => ({ names: [`g${i}.com`], ports: [{ protocol: "TCP", port: 443 }] }));
  assert.ok(validateHostsLimits(manyGroups).some((e) => e.includes("Maximum 16")));

  // Too many names in a group
  const bigGroup = [{ names: Array.from({ length: 33 }, (_, i) => `n${i}.com`), ports: [{ protocol: "TCP", port: 443 }] }];
  assert.ok(validateHostsLimits(bigGroup).some((e) => e.includes("Maximum 32")));

  // Too many ports in a group
  const manyPorts = [{ names: ["a.com"], ports: Array(33).fill({ protocol: "TCP", port: 443 }) }];
  assert.ok(validateHostsLimits(manyPorts).some((e) => e.includes("Maximum 32 ports")));

  // Invalid name in group
  const badName = [{ names: ["192.168.1.1"], ports: [{ protocol: "TCP", port: 443 }] }];
  assert.ok(validateHostsLimits(badName).some((e) => e.includes("192.168.1.1")));
});

test("host port checks", () => {
  assert.ok(validateHostsLimits([{ names: ["a.com"], ports: [{ protocol: "TCP", port: 1000, endPort: 2000 }] }]).some((e) => e.includes("ranges")));
  assert.ok(validateHostsLimits([{ names: ["a.com"], ports: [{ protocol: "TCP", port: "https" }] }]).some((e) => e.includes("1 to 65535")));
  assert.deepEqual(validateHostsLimits([{ names: ["a.com"], ports: [{ protocol: "UDP", port: 53 }] }]), []);
});
