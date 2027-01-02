import test from "node:test";
import assert from "node:assert/strict";
import { proxyCard, proxyReview } from "./egressProxyCard.js";

const up = { installed: true, desiredPods: 2, readyPods: 2 };
const down = { installed: true, desiredPods: 2, readyPods: 0 };
const many = (count) => Array.from({ length: count }, (_, index) => ({ id: `${index}`, name: `agent-${index}` }));

test("the status uses the real pods and counts agents", () => {
  assert.equal(proxyCard({ proxy: up, agents: { using: 9, total: 12 }, saved: "default" }).status, "Running, 2 of 2 pods. 9 of 12 agents use it.");
  assert.equal(proxyCard({ proxy: up, agents: { using: 1, total: 1 }, saved: "default" }).status, "Running, 2 of 2 pods. 1 of 1 agent uses it.");
  assert.equal(proxyCard({ proxy: up, saved: "off" }).status, "Running, 2 of 2 pods. No agent uses it.");
  assert.equal(proxyCard({ proxy: { ...down, desiredPods: 1 }, saved: "off" }).status, "Not running, 0 of 1 pod.");
});

test("a proxy that isn't running is a problem only for agents that use it", () => {
  assert.equal(proxyCard({ proxy: down, saved: "off" }).problem, "");
  assert.equal(proxyCard({ proxy: down, saved: "off", draft: "required" }).problem, "", "nothing is saved yet");
  assert.equal(proxyCard({ proxy: down, agents: { using: 1, total: 3 }, saved: "off" }).problem.title, "1 agent has no internet access.");
  assert.equal(proxyCard({ proxy: down, agents: { using: 3, total: 3 }, saved: "required" }).problem.title, "3 agents have no internet access.");
  assert.equal(proxyCard({ proxy: down, agents: { using: 0, total: 3 }, saved: "required" }).problem.title, "The proxy isn’t running.");
  assert.equal(proxyCard({ proxy: up, agents: { using: 3, total: 3 }, saved: "required" }).problem, "");
});

test("without the proxy the modes are hidden, unless one has to be turned off", () => {
  assert.equal(proxyCard({ proxy: { installed: false }, saved: "off" }).showModes, false);
  const left = proxyCard({ proxy: { installed: false }, saved: "required" });
  assert.equal(left.showModes, true);
  assert.equal(left.problem.title, "The proxy isn’t installed.");
  assert.equal(left.status, "");
  assert.equal(proxyCard({ proxy: { installed: false }, saved: "required", draft: "off" }).showModes, true);
});

test("agents that haven't switched yet are named", () => {
  const one = proxyCard({ proxy: up, agents: { using: 0, total: 1, pending: many(1) }, saved: "required" }).waiting;
  assert.equal(`${one.title} ${one.text}`, "1 agent hasn’t switched yet. It keeps its current access until the next restart: agent-0.");
  assert.match(proxyCard({ proxy: up, agents: { using: 0, total: 12, pending: many(12) }, saved: "required" }).waiting.text, /agent-9 and 2 more\.$/);
  const off = proxyCard({ proxy: up, agents: { using: 2, total: 2, pending: many(2) }, saved: "off" });
  assert.equal(off.waiting.title, "2 agents still use the proxy.");
  assert.match(off.status, /2 of 2 agents use it/);
});

test("the review lists what the mode changes", () => {
  assert.deepEqual(proxyReview(undefined), []);
  assert.deepEqual(proxyReview({ switchOn: [], switchOff: [], presetsNotApplied: [], modelUnreachable: [], noInternet: [] }), []);
  const items = proxyReview({ switchOn: many(2), switchOff: many(1), presetsNotApplied: [{ preset: "internet-only", agents: 1 }, { preset: "gone", agents: 3 }] }, { "internet-only": "Internet only" });
  assert.equal(items[0].strong, "2 agents will use the proxy.");
  assert.equal(items[1].strong, "1 agent will stop using the proxy.");
  assert.match(items[2].text, /^“Internet only” for 1 agent, “gone” for 3 agents\./);
  assert.ok(items.every((item) => !item.warning));
});

test("agents that lose their model are grouped by address", () => {
  const a = { name: "a", url: "http://10.20.4.7:4000" };
  const items = proxyReview({ modelUnreachable: [a, { ...a, name: "b" }, { name: "c", url: "http://llm.llm.svc", needsNoProxy: true }], noInternet: [{ name: "d" }] });
  assert.equal(items.length, 3);
  assert.equal(items[0].strong, "2 agents may lose their model.");
  assert.equal(items[0].text, "a, b use http://10.20.4.7:4000, which the proxy refuses. Add a preset that opens it before you restart them.");
  assert.match(items[1].text, /^c uses http:\/\/llm\.llm\.svc.*“Skip the proxy for” of the agent or its preset before you restart it\.$/);
  assert.equal(items[2].strong, "1 agent will have no internet access.");
  assert.ok(items.every((item) => item.warning));
});
