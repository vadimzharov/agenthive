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
  const now = Date.parse("2026-01-01T01:00:00Z");
  assert.deepEqual(sparklineCoordinates([{ t: "2026-01-01T01:00:00Z", cpuMillicores: 500 }], 72, 22, now), [{ x: 72, y: 1, breakBefore: false }]);
});


test("CPU sparkline uses time coordinates and breaks long gaps", () => {
  const now = Date.parse("2026-01-01T01:00:00Z");
  const points = [
    { t: "2026-01-01T00:00:00Z", cpuMillicores: 100 },
    { t: "2026-01-01T00:01:00Z", cpuMillicores: 200 },
    { t: "2026-01-01T00:10:00Z", cpuMillicores: 300 },
  ];
  assert.deepEqual(sparklineCoordinates(points, 72, 22, now), [
    { x: 0, y: 14.333333333333334, breakBefore: false },
    { x: 1.2, y: 7.666666666666668, breakBefore: false },
    { x: 12, y: 1, breakBefore: true },
  ]);
});

test("CPU cell text includes a configured limit only when present", async () => {
  const { formatCPUCell } = await import("./usage.js");
  assert.equal(formatCPUCell(890, 2000), "0.89 / 2");
  assert.equal(formatCPUCell(7, 0), "7m");
});
