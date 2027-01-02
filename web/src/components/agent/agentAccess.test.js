import test from "node:test";
import assert from "node:assert/strict";
import { accessApplied, accessChange, accessPayload, accessPreview, pendingSwitch, proxyRoutes, savedAccess, skippedNames } from "./agentAccess.js";

const presets = [
  { metadata: { name: "internet-only" }, spec: { displayName: "Internet only" }, opensInternetDirectly: true },
  { metadata: { name: "llm-gateway" }, spec: { displayName: "LLM gateway", noProxy: ["llm.llm.svc"] } },
  { metadata: { name: "database" }, spec: { displayName: "Database" } },
  { metadata: { name: "company-git" }, spec: { displayName: "Company Git", attach: "required", noProxy: ["git.corp.example"] } },
];
const spec = { egressPresets: ["llm-gateway"], noProxy: ["x.example"] };
const on = { mode: "default", effective: true, applied: true, noProxy: [
  { value: ".svc", source: "agenthive" }, { value: "git.corp.example", source: "preset", preset: "company-git" }, { value: "x.example", source: "agent" },
] };

test("the editor starts with the agent's own values only", () => {
  assert.deepEqual(savedAccess(spec, on), { proxyOn: true, noProxy: ["x.example"], presets: ["llm-gateway"] });
  assert.deepEqual(savedAccess({}, undefined), { proxyOn: false, noProxy: [], presets: [] });
});

test("only changes are sent", () => {
  const saved = savedAccess(spec, on);
  assert.deepEqual(accessPayload(saved, { ...saved }), {});
  assert.deepEqual(accessPayload(saved, { ...saved, proxyOn: false }), { egressProxy: false });
  assert.deepEqual(accessPayload(saved, { ...saved, noProxy: [] }), { noProxy: [] });
  assert.deepEqual(accessPayload(saved, { ...saved, presets: ["database", "llm-gateway"] }), { egressPresets: ["database", "llm-gateway"] });
  const two = { ...saved, presets: ["a", "b"] };
  assert.deepEqual(accessPayload(two, { ...two, presets: ["b", "a"] }), {}, "the order doesn't matter");
});

test("the preview gets the whole draft, and nothing about the proxy while it's off", () => {
  const draft = { proxyOn: false, noProxy: ["x.example"], presets: ["database"] };
  assert.deepEqual(accessPreview(draft, "off"), { egressPresets: ["database"] });
  assert.deepEqual(accessPreview(draft, "optional"), { egressPresets: ["database"], egressProxy: false, noProxy: ["x.example"] });
  assert.equal(accessPreview(draft, "required").egressProxy, true);
});

test("presets apply at once, the proxy and the skipped names at the next restart", () => {
  const saved = savedAccess(spec, on);
  const change = (draft, more = {}) => accessChange({ saved, draft: { ...saved, ...draft }, applied: true, mode: "default", presets, restricted: true, ...more });
  assert.deepEqual(change({}), { payload: {}, changed: false, restart: false, note: "" });
  assert.equal(change({ presets: ["llm-gateway", "database"] }).restart, false);
  assert.match(change({ presets: ["llm-gateway", "database"] }).note, /at once, without a restart/);
  assert.equal(change({ presets: [] }).restart, true, "the preset's names leave NO_PROXY");
  assert.match(change({ presets: [] }).note, /^Changing the skipped names needs a restart.*Presets apply at once\.$/);
  assert.match(change({ noProxy: ["y.example"] }).note, /^Changing the skipped names .*keeps its current access\.$/);
  assert.match(change({ proxyOn: false }).note, /^Turning the proxy off needs a restart/);
});

test("names don't matter without the proxy, and a switch that hasn't happened yet can be undone", () => {
  const saved = { proxyOn: false, noProxy: [], presets: [] };
  assert.equal(accessChange({ saved, draft: { ...saved, noProxy: ["x.example"] }, applied: false, mode: "optional", presets }).restart, false);
  const leaving = { proxyOn: false, noProxy: [], presets: [] };
  assert.equal(accessChange({ saved: leaving, draft: { ...leaving, presets: ["database"] }, applied: true, mode: "off", presets }).restart, false, "only the presets change");
  const waiting = { proxyOn: true, noProxy: [], presets: [] };
  assert.equal(accessChange({ saved: waiting, draft: { ...waiting, proxyOn: false }, applied: false, mode: "optional", presets }).restart, false);
});

test("a warning if the presets leave before the proxy is on", () => {
  const saved = { proxyOn: false, noProxy: [], presets: ["internet-only"] };
  const args = { saved, draft: { ...saved, proxyOn: true, presets: [] }, applied: false, mode: "optional", presets };
  assert.match(accessChange({ ...args, restricted: true }).note, /^Turning the proxy on .* no internet access until it restarts\.$/);
  assert.match(accessChange({ ...args, restricted: false }).note, /Presets apply at once\.$/);
});

test("the banner says why the agent switches", () => {
  const off = { ...on, applied: false };
  assert.equal(pendingSwitch(on, {}), null);
  assert.equal(pendingSwitch(undefined, {}), null);
  assert.match(pendingSwitch({ ...off, mode: "required" }, { egressProxy: false }).text, /^Your admin requires it\./);
  assert.match(pendingSwitch(off, {}).text, /^Your admin turned it on by default\./);
  assert.match(pendingSwitch(off, { egressProxy: true }).text, /^It’s turned on for this agent\./);
  assert.match(pendingSwitch({ mode: "off", effective: false, applied: true }, {}).text, /^Your admin turned the proxy off\./);
  assert.match(pendingSwitch({ mode: "default", effective: false, applied: true }, { egressProxy: false }).text, /^The proxy is turned off for this agent\./);
});

test("only the agent's own capabilities are listed", () => {
  assert.deepEqual(proxyRoutes({}), { proxied: "Agent, Terminal", app: "", internal: "Its own services" });
  const all = proxyRoutes({ toolbox: {}, "browser-headless": {}, buildkit: {}, "k8s-sandbox": {}, "agenthive-access": {} });
  assert.equal(all.proxied, "Agent, Terminal, Toolbox, Browser, Docker builds");
  assert.match(all.app, /^Kubernetes sandbox/);
  assert.equal(all.internal, "Its own services, build service, AgentHive API, Kubernetes API");
});

test("each skipped name is listed once, with where it comes from", () => {
  assert.deepEqual(skippedNames([...on.noProxy, { value: ".svc", source: "agenthive" }], { "company-git": "Company Git" }), [
    { from: "Set for this agent", names: ["x.example"] },
    { from: "From the preset “Company Git”", names: ["git.corp.example"] },
    { from: "Always skipped", names: [".svc"] },
  ]);
});

test("a stopped agent switches when it starts", () => {
  const saved = { proxyOn: false, noProxy: [], presets: [] };
  const result = accessChange({ saved, draft: { ...saved, proxyOn: true }, applied: false, mode: "optional", presets, stopped: true });
  assert.equal(result.restart, false);
  assert.equal(result.note, "Applies when the agent starts.");
  assert.match(pendingSwitch({ mode: "required", effective: true, applied: false }, { stopped: true }).text, /switches when it starts\.$/);
});

test("the tab waits until the saved access is listed", () => {
  const listed = (names) => names.map((name) => ({ name, source: name === "company-git" ? "required" : "chosen" }));
  const draft = { proxyOn: true, noProxy: [], presets: ["database", "internet-only"] };
  const network = (mode, effective, names) => ({ egressProxy: { mode, effective }, effectivePresets: listed(names) });
  assert.equal(accessApplied(null, draft, presets), false);
  assert.equal(accessApplied(network("default", false, ["company-git", "database", "internet-only"]), draft, presets), false);
  assert.equal(accessApplied(network("default", true, ["company-git", "database"]), draft, presets), false);
  assert.equal(accessApplied(network("default", true, ["company-git", "database", "internet-only"]), draft, presets), true);
  assert.equal(accessApplied(network("required", true, ["company-git", "database"]), draft, presets), true, "a preset that doesn't apply isn't waited for");
  assert.equal(accessApplied({ effectivePresets: listed(["database", "internet-only"]) }, { ...draft, proxyOn: false }, presets), true, "an AgentHive version without the proxy");
});
