import test from "node:test";
import assert from "node:assert/strict";
import { defaultProxyChoice, presetNamesForProxy, proxyChoiceChangedPresets } from "./egressProxyDialog.js";

const presets = [
  { name: "default-safe", attach: "default" },
  { name: "default-direct", attach: "default", opensInternetDirectly: true },
  { name: "required-direct", attach: "required", opensInternetDirectly: true },
  { name: "optional", attach: "optional" },
];

test("proxy starts from the fleet default, including a locked required mode", () => {
  assert.equal(defaultProxyChoice("default"), true);
  assert.equal(defaultProxyChoice("required"), true);
  assert.equal(defaultProxyChoice("optional"), false);
});

test("proxy preselection skips direct default presets and retains required presets", () => {
  assert.deepEqual(presetNamesForProxy(presets, true), ["default-safe", "required-direct"]);
  assert.deepEqual(presetNamesForProxy(presets, false), ["default-safe", "default-direct", "required-direct"]);
});

test("toggling proxy recalculates preset defaults only before preset edits", () => {
  assert.deepEqual(proxyChoiceChangedPresets(["default-safe"], presets, false, false), ["default-safe", "default-direct", "required-direct"]);
  assert.deepEqual(proxyChoiceChangedPresets(["manual"], presets, false, true), ["manual"]);
});
