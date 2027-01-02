import test from "node:test";
import assert from "node:assert/strict";
import { changeProxyDialogForm, effectiveEgressProxy, initializeProxyDialogForm, presetNamesForProxy, proxyChoiceChangedPresets } from "./egressProxyDialog.js";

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

test("toggling proxy recalculates preset defaults only before preset edits", () => {
  assert.deepEqual(proxyChoiceChangedPresets(["default-safe"], presets, false, false), ["default-safe", "default-direct"]);
  assert.deepEqual(proxyChoiceChangedPresets(["manual"], presets, false, true), ["manual"]);
});

test("initial form waits for settings and preserves template or existing selections", () => {
  const form = { egressProxy: undefined, egressPresets: ["custom"], buildEgressPresets: ["build-custom"] };
  assert.equal(initializeProxyDialogForm(form, { mode: "default", presets, isNew: true, proxyAvailable: true }).egressProxy, undefined);
  assert.deepEqual(initializeProxyDialogForm(form, { mode: "default", presets, isNew: true, isTemplate: true }), form);
  assert.deepEqual(initializeProxyDialogForm(form, { mode: "default", presets, isNew: false }), form);
});

test("editing and template proxy toggles keep agent, build, and child preset selections", () => {
  const form = { egressProxy: undefined, egressPresets: ["picked"], buildEgressPresets: ["build-picked"], childEgressPresets: ["child-picked"] };
  const toggled = changeProxyDialogForm(form, { proxyOn: false }, { mode: "default", existing: true, originalProxy: undefined });
  assert.equal(toggled.egressProxy, false);
  assert.deepEqual(toggled.egressPresets, ["picked"]);
  assert.deepEqual(toggled.buildEgressPresets, ["build-picked"]);
  assert.deepEqual(toggled.childEgressPresets, ["child-picked"]);
  assert.equal(changeProxyDialogForm(toggled, { proxyOn: true }, { mode: "default", existing: true, originalProxy: undefined }).egressProxy, undefined);
});

test("manual preset changes and build preset changes survive later proxy toggles", () => {
  let form = { egressProxy: undefined, egressPresets: ["default-safe"], buildEgressPresets: ["fleet-build"] };
  form = changeProxyDialogForm(form, { presets: ["manual"] }, { mode: "default" });
  form = changeProxyDialogForm(form, { proxyOn: false }, { mode: "default" });
  form = { ...form, buildEgressPresets: ["manual-build"] };
  form = changeProxyDialogForm(form, { proxyOn: true }, { mode: "default" });
  assert.deepEqual(form.egressPresets, ["manual"]);
  assert.deepEqual(form.buildEgressPresets, ["manual-build"]);
});
