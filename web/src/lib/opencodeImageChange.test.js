import test from "node:test";
import assert from "node:assert/strict";
import { opencodeEditImageChange } from "./opencodeImageChange.js";
import { opencodeUpgradeWarningText } from "./opencodeUpgradeWarning.js";

test("edit image identifies an OpenCode 1.x to 2.x transition", () => {
  const instance = { spec: { mode: "persistent", imageRepository: "ghcr.io/anomalyco/opencode", imageTag: "1.19.6" } };
  const change = opencodeEditImageChange(instance, "ghcr.io/anomalyco/opencode", "2.6.7");
  assert.equal(change.warning.code, "opencode-v1-to-v2");
  assert.match(opencodeUpgradeWarningText(change), /sessions created on 2.x are lost/);
});

test("custom image versions use the unknown-version warning", () => {
  const instance = { agentImageChange: { from: "opencode:latest", to: "opencode:1.19.6", warning: { code: "opencode-version-unknown" } }, spec: { mode: "persistent" } };
  const change = opencodeEditImageChange(instance, "opencode", "custom");
  assert.equal(change.warning.code, "opencode-version-unknown");
  assert.match(opencodeUpgradeWarningText(change), /version is unknown/);
});

test("clearing an OpenCode 1.x pin targets the loaded 2.x definition", () => {
  const instance = { spec: { mode: "persistent", imageRepository: "ghcr.io/anomalyco/opencode", imageTag: "1.19.6" } };
  const change = opencodeEditImageChange(instance, "", "", "ghcr.io/anomalyco/opencode:2.6.7");
  assert.equal(change.warning.code, "opencode-v1-to-v2");
});

test("keeping an OpenCode 1.x pin does not warn", () => {
  const instance = { spec: { mode: "persistent", imageRepository: "ghcr.io/anomalyco/opencode", imageTag: "1.19.6" } };
  assert.equal(opencodeEditImageChange(instance, "ghcr.io/anomalyco/opencode", "1.19.6", "ghcr.io/anomalyco/opencode:2.6.7"), null);
});

test("typing an OpenCode 2.x image warns", () => {
  const instance = { spec: { mode: "persistent", imageRepository: "ghcr.io/anomalyco/opencode", imageTag: "1.19.6" } };
  const change = opencodeEditImageChange(instance, "ghcr.io/anomalyco/opencode", "2.7.0", "ghcr.io/anomalyco/opencode:2.6.7");
  assert.equal(change.warning.code, "opencode-v1-to-v2");
});
