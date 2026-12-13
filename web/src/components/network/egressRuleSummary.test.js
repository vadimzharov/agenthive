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
