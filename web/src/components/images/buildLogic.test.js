import test from "node:test";
import assert from "node:assert/strict";
import { agentOverridePayload, agentOverrideVersionWarning, catalogPrefill, mergeToolboxCatalogEntry, toolboxImageName } from "./buildLogic.js";

test("agent build becomes an override payload with build metadata", () => {
  assert.deepEqual(agentOverridePayload({
    id: "build-1", definitionID: "claude", cliVersion: "2.1.0",
    reference: "registry.example/team/claude:tag@sha256:abc",
  }), { reference: "registry.example/team/claude:tag@sha256:abc", cliVersion: "2.1.0", buildId: "build-1" });
});

test("only digest pinned agent builds can be applied", () => {
  assert.equal(agentOverridePayload({ definitionID: "claude", reference: "repo:tag" }), null);
  assert.equal(agentOverridePayload({ reference: "repo@sha256:abc" }), null);
});

test("override version warning handles mismatch and unknown versions", () => {
  assert.equal(agentOverrideVersionWarning({ cliVersion: "1" }, "2"), "Image contains CLI 1; definition pins 2.");
  assert.equal(agentOverrideVersionWarning({ cliVersion: "2.1.337" }, "999.0.0"), "Image contains CLI 2.1.337; definition pins 999.0.0.");
  assert.equal(agentOverrideVersionWarning({}, "2"), "version unknown");
  assert.equal(agentOverrideVersionWarning({ cliVersion: "2" }, "2"), "");
});

test("toolbox image names use recipe and tag and choose a free suffix", () => {
  assert.equal(toolboxImageName("base-tools", "2026-01", []), "base-tools-2026-01");
  assert.equal(toolboxImageName("base-tools", "2026-01", [{ name: "base-tools-2026-01" }]), "base-tools-2026-01-2");
  assert.equal(toolboxImageName("base-tools", "2026-01", [
    { name: "base-tools-2026-01" }, { name: "base-tools-2026-01-2" },
  ]), "base-tools-2026-01-3");
});

test("catalog prefill records the source build and uses an available name", () => {
  assert.deepEqual(catalogPrefill({
    id: "b1", recipe: "base-tools", tag: "stable", reference: "registry.example/tools:stable",
  }, undefined, false, [{ name: "base-tools-stable" }]), {
    name: "base-tools-stable-2", repository: "registry.example/tools", tag: "stable",
    description: "", isDefault: false, sourceBuild: "b1",
  });
});

test("catalog merge keeps concurrently added entries and avoids name collisions", () => {
  const initial = [{ name: "other" }];
  assert.deepEqual(mergeToolboxCatalogEntry(initial, { name: "image", sourceBuild: "b2" }), [
    { name: "other" }, { name: "image", sourceBuild: "b2" },
  ]);
  assert.deepEqual(mergeToolboxCatalogEntry([{ name: "image" }], { name: "image", sourceBuild: "b2" }), [
    { name: "image" }, { name: "image-2", sourceBuild: "b2" },
  ]);
  const alreadyAdded = [{ name: "image", sourceBuild: "b2" }];
  assert.equal(mergeToolboxCatalogEntry(alreadyAdded, { name: "image", sourceBuild: "b2" }), alreadyAdded);
});
