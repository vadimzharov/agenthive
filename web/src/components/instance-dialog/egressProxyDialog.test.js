import test from "node:test";
import assert from "node:assert/strict";
import { effectiveEgressProxy, presetNamesForProxy, proxyChoiceChangedPresets } from "./egressProxyDialog.js";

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
