import test from "node:test";
import assert from "node:assert/strict";
import { resourcePayload } from "./resourcePayload.js";

test("resource payload preserves unchanged edit values and sends empty to follow defaults", () => {
  assert.deepEqual(resourcePayload({ resourceRequestsCpu: "500m", resourceRequestsMemory: "1Gi", resourceLimitsCpu: "2", resourceLimitsMemory: "3Gi" }), {
    resourceRequestsCpu: "500m", resourceRequestsMemory: "1Gi", resourceLimitsCpu: "2", resourceLimitsMemory: "3Gi",
  });
  assert.deepEqual(resourcePayload({ resourceRequestsCpu: "", resourceRequestsMemory: "1Gi", resourceLimitsCpu: "", resourceLimitsMemory: "3Gi" }), {
    resourceRequestsCpu: "", resourceRequestsMemory: "1Gi", resourceLimitsCpu: "", resourceLimitsMemory: "3Gi",
  });
});
