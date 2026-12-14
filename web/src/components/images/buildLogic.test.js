import test from "node:test";
import assert from "node:assert/strict";
import { agentOverridePayload, agentOverrideVersionWarning } from "./buildLogic.js";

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
