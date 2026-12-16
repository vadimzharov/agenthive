import test from "node:test";
import assert from "node:assert/strict";
import { agentReadyState } from "./agentReady.js";

test("a Degraded agent with its pod ready can connect", () => {
  assert.deepEqual(agentReadyState({ phase: "Degraded", agentReady: true, message: "buildkitd is unavailable" }), { ready: true, message: "" });
});

test("a Provisioning agent without a ready pod waits with the reason", () => {
  assert.deepEqual(agentReadyState({ phase: "Provisioning", agentReady: false, message: "being created" }), {
    ready: false,
    message: "The agent isn't ready yet (Provisioning — being created). This tab will load once the agent's pod is ready.",
  });
});

test("a finished task keeps the finished message", () => {
  assert.equal(agentReadyState({ phase: "Succeeded", agentReady: false }).message, "This task has finished -- its container is no longer running.");
});
