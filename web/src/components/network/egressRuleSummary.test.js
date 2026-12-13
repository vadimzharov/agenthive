import { test } from "node:test";
import assert from "node:assert/strict";
import { egressRuleSummary, summarizeEgressRules, ruleExamples } from "./egressRuleSummary.js";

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
