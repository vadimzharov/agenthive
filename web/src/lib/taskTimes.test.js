import test from "node:test";
import assert from "node:assert/strict";
import { formatLocalTime, formatLocalTimestamp, formatShortTime, formatDuration, taskSummary, taskCompactLine } from "./taskTimes.js";

const d = new Date("2026-11-27T14:02:11Z");
const end = new Date("2026-11-27T14:37:40Z");
const ms = end.getTime() - d.getTime(); // 35m 29s = 2129000

test("formatLocalTime", () => {
  // Note: output depends on local timezone; check the structure.
  const s = formatLocalTime(d);
  assert.match(s, /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/);
});

test("formatLocalTime handles invalid", () => {
  assert.equal(formatLocalTime(null), "");
  assert.equal(formatLocalTime(new Date("invalid")), "");
  assert.equal(formatLocalTime(undefined), "");
});

test("formatShortTime", () => {
  const s = formatShortTime(d);
  assert.match(s, /^\d{2}:\d{2}$/);
});

test("formatShortTime handles invalid", () => {
  assert.equal(formatShortTime(null), "");
});

test("formatDuration: under a minute", () => {
  assert.equal(formatDuration(45000), "45s");
  assert.equal(formatDuration(0), "<1m");
});

test("formatDuration: minutes", () => {
  assert.equal(formatDuration(2129000), "35m 29s");
  assert.equal(formatDuration(300000), "5m");
});

test("formatDuration: over an hour", () => {
  assert.equal(formatDuration(3720000), "1h 02m");
  assert.equal(formatDuration(7200000), "2h 00m");
});

test("formatDuration: negative/null", () => {
  assert.equal(formatDuration(-1), "");
  assert.equal(formatDuration(null), "");
  assert.equal(formatDuration(undefined), "");
});

test("taskSummary: full", () => {
  const s = taskSummary(d, end, "Succeeded");
  assert.ok(s.includes("Started"));
  assert.ok(s.includes("Finished"));
  assert.ok(s.includes("35m 29s"));
  assert.ok(s.includes("Succeeded"));
});

test("taskSummary: missing start", () => {
  const s = taskSummary(null, end, "Succeeded");
  assert.ok(s.includes("Finished"));
  assert.ok(!s.includes("Started"));
  assert.ok(!s.includes("35m"));
});

test("taskSummary: missing end", () => {
  const s = taskSummary(d, null, "Running");
  assert.ok(s.includes("Started"));
  assert.ok(!s.includes("Finished"));
});

test("taskSummary: both missing", () => {
  const s = taskSummary(null, null, "Running");
  assert.equal(s, "Running");
});

test("taskCompactLine: finished", () => {
  const s = taskCompactLine(d, end, "Succeeded");
  assert.ok(s.startsWith("ran"));
  assert.ok(s.includes("→"));
  assert.ok(s.includes("35m 29s"));
});

test("taskCompactLine: running", () => {
  const s = taskCompactLine(d, null, "Running");
  assert.ok(s.startsWith("started"));
  assert.ok(s.includes("elapsed"));
});

test("taskCompactLine: missing start", () => {
  const s = taskCompactLine(null, end, "Succeeded");
  assert.ok(s.startsWith("finished"));
});

test("taskCompactLine: both missing", () => {
  assert.equal(taskCompactLine(null, null, "Running"), "");
});

test("formatLocalTimestamp", () => {
  const s = formatLocalTimestamp(d);
  assert.ok(s.length > 0);
  assert.ok(s.includes("UTC"));
});
