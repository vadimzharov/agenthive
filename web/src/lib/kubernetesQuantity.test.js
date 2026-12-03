import test from "node:test";
import assert from "node:assert/strict";
import { compareKubernetesQuantities, isKubernetesQuantity } from "./kubernetesQuantity.js";

test("compares Kubernetes decimal and binary quantities", () => {
  assert.equal(compareKubernetesQuantities("512Mi", "1Gi"), -1);
  assert.equal(compareKubernetesQuantities("1000m", "1"), 0);
  assert.equal(compareKubernetesQuantities("2Gi", "1500Mi"), 1);
});

test("recognizes valid quantity forms and rejects malformed input", () => {
  assert.equal(isKubernetesQuantity("250m"), true);
  assert.equal(isKubernetesQuantity(""), true);
  assert.equal(isKubernetesQuantity("oops"), false);
});
