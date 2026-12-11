import test from "node:test";
import assert from "node:assert/strict";
import { buildDigestReference, buildReference, catalogPrefill, defaultBuildTag, dockerfileLineFromError, formatBuildDuration } from "./buildLogic.js";

test("default build tag uses UTC recipe date and time", () => {
  assert.equal(defaultBuildTag("agent-tools", new Date("2026-12-11T04:05:00Z")), "agent-tools-20261211-0405");
});

test("duration formats seconds and minutes", () => {
  assert.equal(formatBuildDuration("2026-01-01T00:00:00Z", "2026-01-01T00:00:03Z"), "3s");
  assert.equal(formatBuildDuration("2026-01-01T00:00:00Z", "2026-01-01T00:02:07Z"), "2m 7s");
});

test("parses BuildKit Dockerfile line markers", () => {
  assert.equal(dockerfileLineFromError("failed at Dockerfile:42: command"), 42);
  assert.equal(dockerfileLineFromError("build failed"), null);
});

test("formats target refs, digests and catalog prefill", () => {
  const reference = buildReference("https://registry.example/team/", "/tools", "stable");
  assert.equal(reference, "registry.example/team/tools:stable");
  const build = { id: "build-1", recipe: "tools", reference, digest: "sha256:abcd" };
  assert.equal(buildDigestReference(reference, build.digest), "registry.example/team/tools@sha256:abcd");
  assert.deepEqual(catalogPrefill(build, "tools"), {
    name: "tools", repository: "registry.example/team/tools", tag: "stable", description: "", isDefault: false, sourceBuild: "build-1",
  });
});
