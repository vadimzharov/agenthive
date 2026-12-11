import { test } from "node:test";
import assert from "node:assert/strict";
import { downsampleTooltip, formatCPU, formatMemory, formatPodCount, peakPercent, showsResourceRequests, splitGaps } from "./metrics.js";

test("CPU and memory use the requested display units", () => {
  assert.equal(formatCPU(7), "7m CPU");
  assert.equal(formatCPU(0), "0m CPU");
  assert.equal(formatCPU(890), "0.89 CPU");
  assert.equal(formatMemory(455 * 1048576), "455 MiB");
  assert.equal(formatMemory(512 * 1024), "512 KiB");
  assert.equal(formatMemory(2 * 1073741824), "2.00 GiB");
  assert.equal(formatPodCount(1), "1 pod");
  assert.equal(formatPodCount(2), "2 pods");
  assert.equal(showsResourceRequests("Sandbox"), false);
  assert.equal(showsResourceRequests("agent"), true);
});

test("gap detection skips the time before the first sample", () => {
  const p = (t) => ({ t: new Date(t).toISOString() });
  assert.deepEqual(splitGaps([p(0), p(60000), p(600000)]), [{ from: 120000, to: 600000 }]);
});

test("long range tooltip identifies max bucket and peak percent uses peak", () => {
  assert.match(downsampleTooltip({ t: "2026-12-10T12:00:00Z" }, 1200000), /max/);
  assert.equal(peakPercent([{ value: 90 }, { value: 120 }], 100), 120);
  assert.equal(peakPercent([{ value: 3 }], 0), null);
});
