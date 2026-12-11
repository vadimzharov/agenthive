import test from "node:test";
import assert from "node:assert/strict";
import { memoryBarModel, sparklineCoordinates } from "./usage.js";

test("memory bar turns amber at 90 percent and has no bar without a limit", () => {
  assert.equal(memoryBarModel({ workingSetBytes: 89, limitBytes: 100 }).hot, false);
  assert.equal(memoryBarModel({ workingSetBytes: 90, limitBytes: 100 }).hot, true);
  assert.equal(memoryBarModel({ workingSetBytes: 90, limitBytes: 0 }), null);
});

test("CPU sparkline handles empty and one-point histories", () => {
  assert.deepEqual(sparklineCoordinates([]), []);
  assert.deepEqual(sparklineCoordinates([{ cpuMillicores: 500 }]), [{ x: 36, y: 1 }]);
});
