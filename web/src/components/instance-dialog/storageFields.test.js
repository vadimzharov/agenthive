import test from "node:test";
import assert from "node:assert/strict";
import { storageCurrentText, storageShrinkError } from "./storageFields.js";

test("rejects a requested volume shrink", () => {
  assert.equal(storageShrinkError("9Gi", "10Gi"), "Volumes can only grow; current size is 10Gi");
  assert.equal(storageShrinkError("10Gi", "10Gi"), "");
});

test("describes normal, pending, and in-flight volume sizes", () => {
  assert.equal(storageCurrentText({ capacity: "10Gi", requestedSize: "10Gi" }), "Current: 10Gi");
  assert.equal(storageCurrentText({ capacity: "8Gi", requestedSize: "10Gi" }), "Current: 8Gi · Requested: 10Gi");
  assert.equal(storageCurrentText({ capacity: "8Gi", requestedSize: "10Gi", resizePending: true }), "Resize finishes on restart");
});
