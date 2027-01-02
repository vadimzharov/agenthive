import assert from "node:assert/strict";
import { after, test } from "node:test";
import { fileURLToPath } from "node:url";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";
import {
  effectivePresets, fixModelProblem, hasNoInternet, missingPresets, modelProblem, namesWithoutPreset, noProxyError, parseNoProxy, presetRow, syncNoProxyText,
} from "./egressProxyFields.js";

const PRESETS = [
  { metadata: { name: "internet-only" }, opensInternetDirectly: true, spec: { displayName: "Internet only", attach: "default", egress: [{ to: [{ ipBlock: { cidr: "0.0.0.0/0" } }] }] } },
  { metadata: { name: "llm" }, spec: { displayName: "LLM gateway", attach: "optional", noProxy: ["litellm.litellm.svc", ".corp.example"], egress: [{ to: [{ ipBlock: { cidr: "10.1.2.3/32" } }], ports: [{ protocol: "TCP", port: 4000 }] }] } },
  { metadata: { name: "logs" }, spec: { attach: "required", egress: [] } },
  { metadata: { name: "broken" }, status: { conditions: [{ type: "Valid", status: "False", message: "Port 0 is not valid." }] }, spec: { egress: [] } },
];
const [INTERNET, LLM, LOGS, BROKEN] = PRESETS;

test("a second name can be typed one character at a time", () => {
  let text = "";
  for (const char of "a.example, b.example") {
    const typed = text + char;
    text = syncNoProxyText(typed, parseNoProxy(typed));
    assert.equal(text, typed);
  }
  assert.deepEqual(parseNoProxy(text), ["a.example", "b.example"]);
  assert.equal(syncNoProxyText(text, ["a.example", "b.example", "c.example"]), "a.example, b.example, c.example", "a change from outside is shown");
  assert.equal(syncNoProxyText("a.example", []), "");
});

test("names follow the server's rules", () => {
  for (const name of ["git.corp.example", ".internal.example", "host", "10.1.2.3", "fd00::1", "name.example."]) assert.equal(noProxyError([name]), "", name);
  for (const name of ["*.example.com", "..example", ".", "10.0.0.0/8", "host:443", "http://a.example", "Git.example", "-a.example", "999.1.1.1", ".10.1.2.3"]) assert.match(noProxyError(["ok.example", name]), /isn’t a host name/, name);
  assert.match(noProxyError(Array.from({ length: 33 }, (_, i) => `a${i}.example`)), /at most 32/);
});

test("names that no preset lists are found, with leading dots", () => {
  assert.deepEqual(namesWithoutPreset(["litellm.litellm.svc", "git.corp.example", "corp.example", "x.example"], [LLM]), ["corp.example", "x.example"]);
});

test("a row says what the preset means with the proxy", () => {
  const row = (preset, mode, proxyOn, selected = []) => presetRow({ preset, mode, proxyOn, selected });
  assert.equal(row(INTERNET, "off", false, ["internet-only"]).pill, "");
  assert.equal(row(INTERNET, "default", false, ["internet-only"]).warning, "");
  assert.equal(row(INTERNET, "default", true).pill, "Around the proxy");
  assert.equal(row(INTERNET, "default", true).warning, "");
  assert.match(row(INTERNET, "default", true, ["internet-only"]).warning, /go around the proxy\. Remove it/);
  const refused = row(INTERNET, "required", true, ["internet-only"]);
  assert.deepEqual([refused.pill, refused.checked, refused.disabled], ["Not with the proxy", false, true]);
  assert.deepEqual(row(LLM, "optional", true).notes, ["Skips the proxy for litellm.litellm.svc, .corp.example"]);
  assert.deepEqual(row(LLM, "optional", false).notes, []);
  assert.deepEqual([row(LOGS, "off", false).checked, row(LOGS, "off", false).disabled, row(LOGS, "off", false).notes], [true, true, ["Required by your admin"]]);
  assert.deepEqual([row(BROKEN, "off", false).disabled, row(BROKEN, "off", false).problem], [true, "Port 0 is not valid."]);
  assert.equal(row(BROKEN, "off", false, ["broken"]).disabled, false, "a selected invalid preset can be removed");
});

test("which presets apply, and which are gone", () => {
  const names = (options) => effectivePresets({ presets: PRESETS, ...options }).map((preset) => preset.metadata.name);
  assert.deepEqual(names({ selected: ["internet-only"], mode: "default" }), ["internet-only", "logs"]);
  assert.deepEqual(names({ selected: ["internet-only"], mode: "required" }), ["logs"]);
  assert.deepEqual(missingPresets(["llm", "deleted"], PRESETS), ["deleted"]);
});

test("the model warning and its fix", () => {
  const host = "litellm.litellm.svc";
  for (const model of [undefined, {}, { result: "ok", host }, { result: "unknown", host }, { result: "opened", host }]) assert.equal(modelProblem(model, PRESETS), null);
  const both = modelProblem({ result: "refused", host, presets: ["llm"], needsNoProxy: true }, PRESETS);
  assert.equal(both.presetTitle, "LLM gateway");
  assert.deepEqual(fixModelProblem(both, { selected: ["a"], noProxy: ["b.example"] }), { presets: ["a", "llm"], noProxy: ["b.example", host] });
  assert.deepEqual(fixModelProblem(modelProblem({ result: "refused", host, presets: ["llm"] }), { selected: [] }), { presets: ["llm"] });
  assert.deepEqual(fixModelProblem(modelProblem({ result: "opened", host, presets: [], needsNoProxy: true }), { noProxy: [] }), { noProxy: [host] });
  assert.equal(modelProblem({ result: "refused", host, presets: null }).preset, "");
});

test("no internet access", () => {
  const check = (options) => hasNoInternet({ restricted: true, proxyOn: false, presets: PRESETS, selected: [], ...options });
  assert.equal(check({}), true);
  assert.equal(check({ selected: ["internet-only"] }), false);
  assert.equal(check({ proxyOn: true }), false);
  assert.equal(check({ restricted: false }), false);
});

// Renders the real component, with Vite as in the app.
const vite = await createServer({ root: fileURLToPath(new URL("../../../", import.meta.url)), configFile: false, logLevel: "silent", appType: "custom", server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true }, oxc: { jsx: { runtime: "automatic" } } });
after(() => vite.close());
const { EgressProxyFields } = await vite.ssrLoadModule("/src/components/network/EgressProxyFields.jsx");
const render = (props) => renderToStaticMarkup(React.createElement(EgressProxyFields, { presets: PRESETS, ...props }));
const textOf = (html) => html.replace(/<[^>]+>/g, "").replace(/&#x27;/g, "'");

test("the fields show elements and the texts of the mockup", () => {
  const html = render({ mode: "default", proxyOn: true, noProxy: ["x.example"], selected: ["llm"], model: { result: "refused", host: "gw.corp.example", presets: ["llm"] } });
  const text = textOf(html);
  assert.doesNotMatch(html, /\[object|className|undefined/);
  assert.match(text, /Already skipped: this agent’s own services, the Kubernetes API, and litellm\.litellm\.svc \.corp\.example from its presets\./);
  assert.match(text, /The proxy refuses gw\.corp\.example, because it’s a private address\. The preset “LLM gateway” opens it\.Add preset/);
  assert.match(text, /Check that a preset opens x\.example\./);
  assert.match(text, /Direct connections \(egress presets\)/);
});

test("the locked, the switched off and the unavailable proxy", () => {
  const required = textOf(render({ mode: "required", proxyOn: false }));
  assert.match(required, /Use the egress proxyRequiredRequired by your admin\. Web traffic/);
  assert.match(required, /Internet onlyNot with the proxy/);
  const switchedOff = textOf(render({ mode: "optional", proxyOn: false, noInternet: true }));
  assert.match(switchedOff, /This agent will have no internet access\. Add a preset that opens it\./);
  assert.doesNotMatch(switchedOff, /Skip the proxy for|Around the proxy/);
  const off = textOf(render({ mode: "off", proxyOn: true }));
  assert.doesNotMatch(off, /egress proxy|Around the proxy/);
  assert.match(off, /Egress presets/);
});
