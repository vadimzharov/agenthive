import test from "node:test";
import assert from "node:assert/strict";
import { changeProxyDialogForm, effectiveEgressProxy, networkSummary, newAgentNetwork, presetNamesForProxy } from "./egressProxyDialog.js";
import { egressProxyPayload, proxySettingsChanged } from "./egressProxyPayload.js";

const presets = [
  { name: "default-safe", attach: "default" },
  { name: "default-direct", attach: "default", opensInternetDirectly: true },
  { name: "required-direct", attach: "required", opensInternetDirectly: true },
  { name: "optional", attach: "optional" },
];

test("effective proxy choice follows all fleet modes for empty and explicit values", () => {
  assert.deepEqual(["off", "optional", "default", "required"].map((mode) => effectiveEgressProxy(mode, undefined)), [false, false, true, true]);
  assert.deepEqual(["off", "optional", "default", "required"].map((mode) => effectiveEgressProxy(mode, true)), [false, true, true, true]);
  assert.deepEqual(["off", "optional", "default", "required"].map((mode) => effectiveEgressProxy(mode, false)), [false, false, false, true]);
});

test("proxy preselection skips direct default presets and retains required presets", () => {
  assert.deepEqual(presetNamesForProxy(presets, true), ["default-safe"]);
  assert.deepEqual(presetNamesForProxy(presets, false), ["default-safe", "default-direct"]);
});

// Opens the dialog, applies the changes, and returns the form and what a save
// would send.
function flow({ mode, restricted = true, spec, changes = [] }) {
  const empty = { egressProxy: undefined, noProxy: [], egressPresets: [], buildEgressPresets: ["build-picked"] };
  let form = spec ? { ...empty, ...spec } : newAgentNetwork(empty, { mode, presets });
  let touched = false;
  for (const change of changes) {
    if ("presets" in change) touched = true;
    form = changeProxyDialogForm(form, change, { mode, originalProxy: spec?.egressProxy, presets, preselect: !spec && !touched });
  }
  const sent = egressProxyPayload({ mode, restricted, proxyOn: form.egressProxy, effectiveProxyOn: effectiveEgressProxy(mode, form.egressProxy), noProxy: form.noProxy, presets: form.egressPresets, original: spec, forCreate: !spec });
  return { form, sent, changed: proxySettingsChanged(form, spec, mode) };
}

test("an untouched new agent follows the fleet mode", () => {
  const direct = ["default-direct", "default-safe"];
  assert.deepEqual(flow({ mode: "off" }).sent, { egressPresets: direct });
  assert.deepEqual(flow({ mode: "off", restricted: false }).sent, {});
  assert.deepEqual(flow({ mode: "optional" }).sent, { noProxy: [], egressPresets: direct });
  assert.deepEqual(flow({ mode: "default" }).sent, { noProxy: [], egressPresets: ["default-safe"] });
  assert.deepEqual(flow({ mode: "required", restricted: false }).sent, { noProxy: [], egressPresets: ["default-safe"] });
});

test("a new agent's preselected presets follow the checkbox until they're changed", () => {
  const off = flow({ mode: "default", changes: [{ proxyOn: false }] });
  assert.deepEqual(off.sent, { egressProxy: false, noProxy: [], egressPresets: ["default-direct", "default-safe"] });
  const on = flow({ mode: "optional", changes: [{ proxyOn: true }] });
  assert.deepEqual(on.sent, { egressProxy: true, noProxy: [], egressPresets: ["default-safe"] });
  const picked = flow({ mode: "default", changes: [{ presets: ["optional"] }, { proxyOn: false }] });
  assert.deepEqual(picked.form.egressPresets, ["optional"]);
  assert.deepEqual(picked.form.buildEgressPresets, ["build-picked"]);
  const back = flow({ mode: "default", changes: [{ proxyOn: false }, { proxyOn: true }] });
  assert.deepEqual(back.sent, { noProxy: [], egressPresets: ["default-safe"] });
});

test("an existing agent keeps its presets, and only changes are sent", () => {
  const spec = { egressPresets: ["optional"], noProxy: ["git.example"] };
  assert.deepEqual(flow({ mode: "default", spec }).sent, {});
  assert.equal(flow({ mode: "default", spec }).changed, false);
  const off = flow({ mode: "default", spec, changes: [{ proxyOn: false }] });
  assert.deepEqual([off.sent, off.changed, off.form.egressPresets], [{ egressProxy: false }, true, ["optional"]]);
  const back = flow({ mode: "default", spec, changes: [{ proxyOn: false }, { proxyOn: true }] });
  assert.deepEqual([back.sent, back.changed, back.form.egressProxy], [{}, false, undefined]);
  const own = flow({ mode: "default", spec: { ...spec, egressProxy: true }, changes: [{ proxyOn: false }, { proxyOn: true }] });
  assert.deepEqual([own.sent, own.changed], [{}, false]);
  assert.deepEqual(flow({ mode: "default", restricted: false, spec, changes: [{ presets: [] }] }).sent, { egressPresets: [] });
  assert.deepEqual(flow({ mode: "optional", spec, changes: [{ proxyOn: true }, { noProxy: [] }] }).sent, { egressProxy: true, noProxy: [] });
});

test("the review names the proxy, the presets and the skipped names", () => {
  assert.deepEqual(networkSummary({ mode: "off", presets, selected: ["optional"] }), ["optional"]);
  assert.deepEqual(networkSummary({ mode: "optional", proxyOn: false, noProxy: ["a.example"], presets, selected: [] }), ["Egress proxy off"]);
  assert.deepEqual(networkSummary({ mode: "required", proxyOn: true, noProxy: ["a.example"], presets, selected: ["default-direct", "gone"] }), ["Egress proxy on", "default-direct (not applied)", "gone", "Skips the proxy for a.example"]);
});
