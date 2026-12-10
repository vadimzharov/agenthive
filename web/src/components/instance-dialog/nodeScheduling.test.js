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
