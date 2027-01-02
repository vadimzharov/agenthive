import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { howToChange, lineDetail, lineExplanation, lineName, placeText, REASONS, stateText, summarySentence } from "./diagramWords.js";

const out = (internet, privateNet, cluster) => ({ in: [], out: [{ id: "internet", state: internet }, { id: "private", state: privateNet }, { id: "cluster", state: cluster }] });
const STATES = ["allowed", "partly", "blocked", "ownerCanAdd", "problem"];

test("a blocked line never reads as allowed, an allowed one never as blocked", () => {
  for (const side of ["in", "out"]) for (const id of ["internet", "public", "cluster", "agenthive", "dns"]) for (const reason of Object.keys(REASONS)) {
    if (["open", "private-ranges", "pod-cidr", "cilium-entity", "buildkit"].includes(reason)) continue;
    assert.doesNotMatch(lineExplanation(side, { id, state: "blocked", reason }), /opened|always open|no rule limits/i, `${side} ${id} ${reason}`);
    if (!["build-ingress", "no-ports", "no-ingress-peer"].includes(reason)) assert.doesNotMatch(lineExplanation(side, { id, state: "allowed", reason, presets: ["x"] }), /blocked|no rule lets|no egress preset/i, `${side} ${id} ${reason}`);
  }
});

test("the summary names every destination with its own state", () => {
  assert.equal(summarySentence(out("allowed", "allowed", "allowed")), "This agent can connect anywhere the cluster allows.");
  assert.equal(summarySentence(out("allowed", "ownerCanAdd", "blocked"), "New agents"), "New agents can reach the internet, but not your private network or other apps in the cluster.");
  assert.equal(summarySentence(out("blocked", "allowed", "blocked")), "This agent can reach your private network, but not the internet or other apps in the cluster.");
  assert.equal(summarySentence(out("partly", "partly", "partly")), "This agent can reach only parts of the internet, parts of your private network and some other apps in the cluster.");
  assert.equal(summarySentence(out("allowed", "blocked", "partly")), "This agent can reach the internet and some other apps in the cluster, but not your private network.");
  for (const a of STATES) for (const b of STATES) for (const c of STATES) {
    const text = summarySentence(out(a, b, c));
    const [reach, not = ""] = text.includes("can't reach") ? ["", text] : text.split("but not");
    if (a === "allowed" && b === "allowed" && c === "allowed") continue;
    for (const [state, label] of [[a, "the internet"], [b, "your private network"], [c, "other apps in the cluster"]]) {
      const closed = !["allowed", "partly"].includes(state);
      assert.equal(not.includes(label), closed, text);
      assert.equal(reach.includes(label), !closed, text);
    }
  }
  const broken = { ...out("allowed", "blocked", "blocked"), in: [{ id: "public", state: "problem" }] };
  assert.match(summarySentence(broken), /private network.*Public hostnames stop answering\./);
});

test("details name places, ports, exceptions and presets", () => {
  assert.equal(placeText({ kind: "cidr", value: "0.0.0.0/0", except: ["10.0.0.0/8", "192.168.0.0/16"], ports: ["TCP 443"] }), "0.0.0.0/0, except 2 ranges, port 443");
  assert.equal(placeText({ kind: "namespace", value: "litellm", namespace: "litellm", podLabels: ["app=x"], ports: ["TCP 4000", "UDP 53"] }), "namespace litellm, pods with app=x, ports 4000, UDP 53");
  assert.equal(lineDetail("out", { id: "internet", state: "partly", places: [{ value: "a" }, { value: "b" }, { value: "c" }] }), "Only a; b and 1 more");
  assert.equal(lineDetail("in", { id: "public", state: "partly", places: [{ kind: "namespace", value: "ingress-nginx" }] }), "Only from namespace ingress-nginx");
  assert.equal(lineDetail("out", { id: "private", state: "ownerCanAdd", canAdd: ["unrestricted", "git"] }, { unrestricted: "Unrestricted" }), "Owner can add “Unrestricted” or “git”");
  assert.equal(lineDetail("out", { id: "dns", state: "allowed", reason: "policy" }), "Always allowed");
  assert.equal(lineDetail("out", { id: "dns", state: "allowed", reason: "open" }), "Allowed");
});

test("public hostname details include AgentHive proxy traffic", () => {
  const text = lineExplanation("in", { id: "public", state: "allowed", reason: "policy" });
  assert.match(text, /ingress controller or gateway/);
  assert.match(text, /AgentHive then proxies the request to the agent/);
});

test("unknown values from a newer server stay neutral", () => {
  assert.equal(stateText("future"), "Unknown");
  assert.equal(lineName("out", "future"), "Other connection");
  assert.match(lineExplanation("out", { id: "future", state: "future", reason: "future" }), /doesn’t explain/);
  assert.equal(typeof howToChange("in", { id: "future", state: "future" }), "string");
});

test("every reason in the server code has a text", () => {
  const go = ["internal/netdiagram/evaluate.go", "internal/apiserver/egress_preview.go"].map((file) => readFileSync(new URL(`../../../../../${file}`, import.meta.url), "utf8")).join("\n");
  const reasons = [...go.matchAll(/(?:\bReason|publicReason)\s*(?::|=|:=)\s*"([^"]+)"/g), ...go.matchAll(/publicReason\s*:?=\s*\w+,\s*"([^"]+)"/g), ...go.matchAll(/blockedIngress\("([^"]+)"\)/g)].map((match) => match[1]);
  assert.ok(reasons.includes("open") && reasons.includes("no-ports"));
  for (const reason of new Set(reasons)) assert.ok(Object.hasOwn(REASONS, reason), reason);
});
