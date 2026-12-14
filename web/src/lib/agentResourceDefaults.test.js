import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { resourceTileRows, resourceTileSavePayload } from "./agentResourceDefaults.js";

const items = [
  // No fleet values: effective values are the definition's; limitsCpu omitted (omitempty).
  { agentType: "claude", displayName: "Claude Code", requestsCpu: "250m", requestsMemory: "512Mi", limitsMemory: "2Gi" },
  // Fleet memory limit set.
  { agentType: "codex", displayName: "Codex", requestsCpu: "250m", requestsMemory: "512Mi", limitsMemory: "4Gi", fleetLimitsMemory: "4Gi" },
  { agentType: "gone", displayName: "gone", requestsCpu: "1", requestsMemory: "1Gi", limitsMemory: "2Gi", fleetRequestsCpu: "1", orphan: true },
];

describe("resourceTileRows", () => {
  it("edits fleet values only and shows definition values as placeholders", () => {
    const [claude, codex] = resourceTileRows(items);
    assert.deepEqual(claude.values, { requestsCpu: "", requestsMemory: "", limitsCpu: "", limitsMemory: "" });
    assert.equal(claude.placeholders.requestsCpu, "250m (definition)");
    assert.equal(claude.placeholders.limitsCpu, "not set (definition)");
    assert.equal(codex.values.limitsMemory, "4Gi");
    assert.equal(codex.values.requestsCpu, "");
  });
});

describe("resourceTileSavePayload", () => {
  it("saving untouched rows sends no fleet values (nothing gets pinned)", () => {
    const payload = resourceTileSavePayload(resourceTileRows(items));
    assert.deepEqual(payload, [
      { agentType: "claude", requestsCpu: "", requestsMemory: "", limitsCpu: "", limitsMemory: "" },
      { agentType: "codex", requestsCpu: "", requestsMemory: "", limitsCpu: "", limitsMemory: "4Gi" },
    ]);
  });

  it("trims edits and tolerates missing fields", () => {
    assert.deepEqual(resourceTileSavePayload([{ agentType: "x", values: { requestsCpu: " 500m " } }]), [
      { agentType: "x", requestsCpu: "500m", requestsMemory: "", limitsCpu: "", limitsMemory: "" },
    ]);
  });
});
