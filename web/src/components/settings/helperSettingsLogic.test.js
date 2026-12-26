import test from "node:test";
import assert from "node:assert/strict";
import { eligibleHelperAgents, helperCandidateReason, helperReasonSentence } from "./helperSettingsLogic.js";

const agent = (overrides = {}) => ({ spec: { id: "one", agentType: "codex", mode: "persistent", capabilities: { "agenthive-docs": {} }, ...overrides } });

test("helper choices include only persistent built-in agents with docs and no unsafe capabilities", () => {
  const list = [agent(), agent({ agentType: "custom" }), agent({ mode: "task" }), agent({ capabilities: {} }), agent({ capabilities: { "agenthive-docs": {}, "agenthive-access": {} } }), agent({ k8sSandboxEnabled: true })];
  assert.deepEqual(eligibleHelperAgents(list), [list[0]]);
});

test("each helper refusal reason has a clear sentence", () => {
  for (const reason of ["agent_not_found", "unsupported_agent_type", "not_persistent", "agenthive_docs_required", "agenthive_access_enabled", "kubernetes_sandbox_enabled"]) {
    assert.match(helperReasonSentence(reason), /\.$/);
  }
});

test("unavailable persistent helper candidates explain the missing requirement", () => {
  assert.equal(helperCandidateReason(agent({ capabilities: { "agenthive-docs": {}, "agenthive-access": {} } })), "has AgentHive access");
  assert.equal(helperCandidateReason(agent({ capabilities: {} })), "missing AgentHive docs capability");
  assert.equal(helperCandidateReason(agent({ k8sSandboxEnabled: true })), "has a Kubernetes sandbox");
  assert.equal(helperCandidateReason(agent()), "");
});
