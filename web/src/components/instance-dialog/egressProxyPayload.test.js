import test from "node:test";
import assert from "node:assert/strict";
import { egressProxyPayload, proxySettingsChanged } from "./egressProxyPayload.js";
import { effectiveEgressProxy } from "./egressProxyDialog.js";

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

test("all fleet modes preserve empty, true, and false agent choices across checkbox and payloads", () => {
  const cases = [
    ["off", undefined, false], ["off", true, false], ["off", false, false],
    ["optional", undefined, false], ["optional", true, true], ["optional", false, false],
    ["default", undefined, true], ["default", true, true], ["default", false, false],
    ["required", undefined, true], ["required", true, true], ["required", false, true],
  ];
  for (const [mode, value, checkbox] of cases) {
    assert.equal(effectiveEgressProxy(mode, value), checkbox, `${mode}/${value}`);
    const create = egressProxyPayload({ mode, proxyOn: value, noProxy: [], presets: [], forCreate: true });
    assert.equal(create.egressProxy, mode === "off" || value === undefined ? undefined : value, `create ${mode}/${value}`);
    const unchangedEdit = egressProxyPayload({ mode, proxyOn: value, noProxy: [], presets: [], original: { egressProxy: value, noProxy: [], egressPresets: [] } });
    assert.deepEqual(unchangedEdit, {}, `edit ${mode}/${value}`);
    const templateDeploy = egressProxyPayload({ mode, proxyOn: value, noProxy: [], presets: [], forCreate: true });
    assert.equal(templateDeploy.egressProxy, create.egressProxy, `template ${mode}/${value}`);
  }
});
