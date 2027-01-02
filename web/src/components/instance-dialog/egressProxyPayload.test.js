import test from "node:test";
import assert from "node:assert/strict";
import { egressProxyPayload, proxySettingsChanged } from "./egressProxyPayload.js";

test("create sends proxy fields for every enabled fleet mode", () => {
  for (const mode of ["optional", "default", "required"]) {
    assert.deepEqual(egressProxyPayload({ mode, proxyOn: mode !== "optional", noProxy: ["git.example"], forCreate: true }), {
      egressProxy: mode !== "optional", noProxy: ["git.example"], ...(mode !== "optional" ? { egressPresets: [] } : {}),
    });
  }
  assert.deepEqual(egressProxyPayload({ mode: "off", proxyOn: false, noProxy: [], forCreate: true }), {});
});

test("presets are sent for Restricted or proxied agents", () => {
  assert.deepEqual(egressProxyPayload({ mode: "off", restricted: true, proxyOn: false, presets: ["safe"], forCreate: true }), { egressPresets: ["safe"] });
  assert.deepEqual(egressProxyPayload({ mode: "optional", proxyOn: true, presets: ["safe"], forCreate: true }), { egressProxy: true, noProxy: [], egressPresets: ["safe"] });
  assert.deepEqual(egressProxyPayload({ mode: "optional", proxyOn: false, presets: ["safe"], forCreate: true }), { egressProxy: false, noProxy: [] });
});

test("edit omits unchanged proxy, NO_PROXY and preset fields", () => {
  assert.deepEqual(egressProxyPayload({
    mode: "default", proxyOn: true, noProxy: ["git.example"], presets: ["safe"],
    original: { egressProxy: true, noProxy: ["git.example"], egressPresets: ["safe"] },
  }), {});
});

test("edit sends only changed fields", () => {
  assert.deepEqual(egressProxyPayload({
    mode: "optional", proxyOn: true, noProxy: ["git.example"], presets: ["new"],
    original: { egressProxy: false, noProxy: [], egressPresets: ["old"] },
  }), { egressProxy: true, noProxy: ["git.example"], egressPresets: ["new"] });
});

test("network change detection includes proxy and sorted NO_PROXY values", () => {
  assert.equal(proxySettingsChanged({ egressProxy: true, noProxy: ["b.example", "a.example"] }, { egressProxy: true, noProxy: ["a.example", "b.example"] }), false);
  assert.equal(proxySettingsChanged({ egressProxy: false, noProxy: [] }, { egressProxy: true, noProxy: [] }), true);
});
