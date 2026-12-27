import test from "node:test";
import assert from "node:assert/strict";
import { agentPageHelperValues, failedAgentHelperValues, failedAgentLogTails } from "./agentFailure.js";

test("agent page helper values use the resolved delivery mode from the instance API", () => {
  const instance = {
    spec: { agentType: "opencode", mode: "persistent", capabilities: { toolbox: {} } },
    toolsDeliveryMode: "image-volume",
    phase: "Running",
  };
  const values = agentPageHelperValues(instance, "status", true, false);
  assert.equal(values.toolsDeliveryMode, "image-volume");
  assert.equal(values.state, "running");
});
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
    { workload: false, containers: [{ name: "clone", logTail: "FAILED_CLONE_LOG_MARKER" }] },
  ] };
  const source = failedAgentHelperValues(instance, "Failed at Helm release (2/2)", "Check the image", "");
  const safe = buildHelperPlaceValues("agent/failed", source);
  assert.equal(safe.agentType, "claude-code");
  assert.equal(safe.toolsDeliveryMode, "copy");
  assert.equal(safe.failedStep, "Failed at Helm release (2/2)");
  assert.equal(safe.hint, "Check the image");
  assert.equal(safe.logs, undefined);
  const logs = failedAgentLogTails(details);
  assert.equal(logs, "WORKLOAD_LOG_MARKER\nFAILED_CLONE_LOG_MARKER");
});
