import test from "node:test";
import assert from "node:assert/strict";
import { customPodLabelRows, customPodLabelsPayload, customPodLabelsChanged, validateCustomPodLabelRows } from "./customPodLabels.js";

test("custom pod labels convert to rows and payloads", () => {
  const labels = { team: "payments", "cost.example.com/center": "1234" };
  assert.deepEqual(customPodLabelRows(labels), [{ key: "team", value: "payments" }, { key: "cost.example.com/center", value: "1234" }]);
  assert.deepEqual(customPodLabelsPayload(true, customPodLabelRows(labels)), { labels });
  assert.deepEqual(customPodLabelsPayload(false, customPodLabelRows(labels)), {});
  assert.equal(customPodLabelsChanged(customPodLabelRows(labels), labels), false);
});

test("custom pod labels validate Kubernetes syntax and reserved names", () => {
  assert.equal(validateCustomPodLabelRows([{ key: "mykubernetes.io/team", value: "payments" }]), "");
  assert.match(validateCustomPodLabelRows([{ key: "x.kubernetes.io/team", value: "payments" }]), /Reserved domain/);
  assert.match(validateCustomPodLabelRows([{ key: "app", value: "agent" }]), /Reserved/);
  assert.match(validateCustomPodLabelRows([{ key: "bad key", value: "x" }]), /valid label characters/);
  assert.match(validateCustomPodLabelRows([{ key: "team", value: "bad/value" }]), /valid label characters/);
  assert.match(validateCustomPodLabelRows([{ key: "team", value: "a" }, { key: "team", value: "b" }]), /Duplicate key/);
});

test("custom pod labels limit the editor to twenty entries", () => {
  assert.match(validateCustomPodLabelRows(Array.from({ length: 21 }, () => ({ key: "", value: "" }))), /at most 20/);
});
