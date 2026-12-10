import assert from "node:assert/strict";
import test from "node:test";
import { nodeSchedulingPayload, validateNodeSchedulingRows } from "./nodeScheduling.js";

test("node scheduling payload is omitted when setting is off", () => {
  assert.deepEqual(nodeSchedulingPayload(false, [{ key: "pool", value: "agents" }], [{ key: "dedicated" }]), {});
});

test("node scheduling payload sends both fields when enabled, including clears", () => {
  assert.deepEqual(nodeSchedulingPayload(true, [{ key: "pool", value: "agents" }], [{ key: "dedicated", operator: "Equal", value: "agent", effect: "NoSchedule" }]), {
    nodeSelector: { pool: "agents" },
    tolerations: [{ key: "dedicated", operator: "Equal", value: "agent", effect: "NoSchedule" }],
  });
  assert.deepEqual(nodeSchedulingPayload(true), { nodeSelector: {}, tolerations: [] });
});

test("node scheduling validation checks duplicates and toleration combinations", () => {
  assert.match(validateNodeSchedulingRows([{ key: "pool" }, { key: "pool" }]), /duplicated/);
  assert.match(validateNodeSchedulingRows([], [{ key: "", operator: "Equal" }]), /empty key/);
  assert.match(validateNodeSchedulingRows([], [{ key: "pool", operator: "Exists", value: "agent" }]), /value must be empty/);
  assert.match(validateNodeSchedulingRows([], [{ key: "pool", effect: "NoSchedule", tolerationSeconds: "30" }]), /only apply/);
  assert.equal(validateNodeSchedulingRows([], [{ key: "", operator: "Exists", effect: "NoExecute", tolerationSeconds: "30" }]), "");
});

test("node scheduling payload includes NoExecute seconds and omits them otherwise", () => {
  assert.deepEqual(nodeSchedulingPayload(true, [], [
    { key: "maintenance", operator: "Exists", value: "", effect: "NoExecute", tolerationSeconds: "45" },
    { key: "dedicated", operator: "Equal", value: "agent", effect: "NoSchedule", tolerationSeconds: "45" },
  ]), {
    nodeSelector: {},
    tolerations: [
      { key: "maintenance", operator: "Exists", value: "", effect: "NoExecute", tolerationSeconds: 45 },
      { key: "dedicated", operator: "Equal", value: "agent", effect: "NoSchedule" },
    ],
  });
});

test("node scheduling validation enforces both row limits", () => {
  const rows = Array.from({ length: 21 }, (_, index) => ({ key: `pool-${index}`, value: "agents" }));
  assert.match(validateNodeSchedulingRows(rows, []), /at most 20 node selector entries/);
  assert.match(validateNodeSchedulingRows([], Array.from({ length: 21 }, () => ({ key: "x", operator: "Exists" }))), /at most 20 tolerations/);
});
