import test from "node:test";
import assert from "node:assert/strict";
import { failedAgentHelperValues, failedWorkloadLogTails } from "./agentFailure.js";
import { buildHelperPlaceValues } from "./context.js";

test("failed agent helper values use instance and pod detail shapes", () => {
  const instance = {
    spec: { agentType: "claude-code", mode: "work" },
    phase: "Failed",
    message: "container exited",
    steps: [{ name: "Helm release", state: "Failed" }],
  };
  const details = { pods: [
    { workload: true, containers: [{ name: "agent", logTail: "WORKLOAD_LOG_MARKER" }] },
    { workload: false, containers: [{ name: "sidecar", logTail: "SIDECAR_LOG_MARKER" }] },
  ] };
  const source = failedAgentHelperValues(instance, "Failed at Helm release (2/2)", "Check the image", "");
  const safe = buildHelperPlaceValues("agent/failed", source);
  assert.equal(safe.agentType, "claude-code");
  assert.equal(safe.failedStep, "Failed at Helm release (2/2)");
  assert.equal(safe.hint, "Check the image");
  assert.equal(safe.logs, undefined);
  const logs = failedWorkloadLogTails(details);
  assert.equal(logs, "WORKLOAD_LOG_MARKER");
  assert.ok(!logs.includes("SIDECAR_LOG_MARKER"));
});
