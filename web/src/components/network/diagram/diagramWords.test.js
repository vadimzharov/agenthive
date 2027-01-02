import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { aroundSentence, changeText, lineTitle, howToChange, lineDetail, lineExplanation, lineName, ORDER, placeText, REASONS, stateText, summarySentence } from "./diagramWords.js";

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
    const [reach, not = ""] = text.includes("can’t reach") ? ["", text] : text.split("but not");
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

const proxied = (more = [], internet = {}) => ({ out: [
  { id: "internet", state: "allowed", reason: "proxy", via: "proxy", ...internet }, ...more,
  { id: "private", state: "blocked", reason: "policy" }, { id: "cluster", state: "blocked", reason: "policy" },
] });
const around = { id: "internet-direct", state: "problem", reason: "around-proxy", presets: ["internet-only"] };
const names = { "internet-only": "Internet only" };

test("the summary names the proxy", () => {
  assert.equal(summarySentence(proxied()), "This agent can reach any public host through the proxy, but not your private network or other apps in the cluster.");
  assert.equal(aroundSentence(proxied()), "");
  assert.equal(aroundSentence(proxied([around])), "It can also go around the proxy.");
  assert.equal(aroundSentence(proxied([around]), "New agents"), "They can also go around the proxy.");
  assert.equal(summarySentence(proxied([], { state: "problem", reason: "proxy-down" })), "This agent can’t reach the internet, because the proxy isn’t running.");
});

test("lines with the proxy", () => {
  const [internet] = proxied().out;
  assert.equal(lineDetail("out", internet), "Any public host, through the proxy");
  assert.equal(lineTitle("out", internet), "Internet: Any public host, through the proxy");
  assert.match(lineExplanation("out", internet), /It logs each host and refuses private addresses\./);
  assert.match(lineExplanation("out", internet, {}, { part: "sandbox" }), /^Apps in the sandbox use the proxy if/);
  assert.match(lineExplanation("out", internet, {}, { part: "build" }), /^Base images and RUN steps/);
  assert.match(howToChange("out", internet), /doesn’t stop an agent from sending data out/);
  const down = { ...internet, state: "problem", reason: "proxy-down" };
  assert.equal(lineTitle("out", down), "Internet: The proxy isn’t running");
  assert.match(howToChange("out", down), /agenthive-egress-proxy pods/);
});

test("a preset that goes around the proxy is never called not reachable", () => {
  assert.equal(lineTitle("out", around, names), "Internet, around the proxy: Open because of “Internet only”");
  assert.match(lineExplanation("out", around, names), /aren’t logged/);
  assert.equal(howToChange("out", around), "To close it, remove the preset.");
});

test("presets that don't apply because of the proxy are explained", () => {
  const line = { ...proxied().out[0], notApplied: ["internet-only"] };
  assert.match(lineExplanation("out", line, names), /“Internet only” doesn’t apply here, because it opens the internet directly\./);
  assert.match(lineExplanation("out", { ...line, notApplied: ["internet-only", "b"] }, names), /“Internet only” and “b” don’t apply here, because they open/);
});

test("private places say what the proxy does", () => {
  const blocked = { id: "private", state: "blocked", reason: "policy" };
  assert.match(lineExplanation("out", blocked, {}, { proxied: true }), /The proxy refuses these addresses too\./);
  assert.doesNotMatch(lineExplanation("out", blocked), /proxy/);
  assert.match(lineExplanation("out", { ...blocked, state: "partly" }, {}, { proxied: true }), /are direct, because the proxy refuses private addresses/);
});

test("an unsaved change says what the line was", () => {
  const direct = { id: "internet", state: "allowed" };
  const through = { id: "internet", state: "allowed", via: "proxy" };
  assert.equal(changeText(direct, { ...direct }), "");
  assert.equal(changeText(through, direct), "was direct");
  assert.equal(changeText(direct, through), "was through the proxy");
  assert.equal(changeText(through, { id: "internet", state: "blocked" }), "was blocked");
  assert.equal(changeText({ id: "private", state: "blocked" }, { id: "private", state: "allowed" }), "was allowed");
  assert.equal(changeText(around, undefined), "new");
});

test("every line with a name is drawn", () => {
  const source = readFileSync(new URL("./diagramWords.js", import.meta.url), "utf8");
  const ids = source.match(/ {2}out: \{([\s\S]*?)\n {2}\},/)[1].match(/"?[a-z-]+"?(?=: ")/g).map((id) => id.replaceAll('"', ""));
  assert.deepEqual([...ids].sort(), [...ORDER.out].sort());
});
