import test from "node:test";
import assert from "node:assert/strict";
import { formatLocalTime, formatLocalTimestamp, formatShortTime, formatDuration, taskSummary, taskCompactLine, taskPodCompactLine } from "./taskTimes.js";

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

test("taskPodCompactLine shows startup age and init tooltip", () => {
  const now = Date.parse("2026-11-27T14:10:00Z");
  const result = taskPodCompactLine({
    createdAt: new Date(now - 125000).toISOString(),
    initContainersDone: 2,
    initContainersTotal: 6,
    currentInitContainer: "agent-tools-copy",
    currentInitStartedAt: new Date(now - 4 * 60 * 1000).toISOString(),
  }, now);
  assert.equal(result.line, "starting · init 2/6 · 2m 5s");
  assert.equal(result.title, "agent-tools-copy");
  assert.equal(result.slow, false);
  assert.equal(result.warning, "");
});

test("taskPodCompactLine warns only after five minutes and includes waiting reason", () => {
  const now = Date.parse("2026-11-27T14:10:00Z");
  const pod = {
    createdAt: new Date(now - 8 * 60 * 1000).toISOString(),
    initContainersDone: 1,
    initContainersTotal: 6,
    currentInitContainer: "agent-tools-copy",
    currentInitStartedAt: new Date(now - 5 * 60 * 1000).toISOString(),
  };
  assert.equal(taskPodCompactLine(pod, now).slow, false);
  pod.currentInitStartedAt = new Date(now - 5 * 60 * 1000 - 1).toISOString();
  const slow = taskPodCompactLine(pod, now);
  assert.equal(slow.slow, true);
  assert.equal(slow.warning, "agent-tools-copy running for 5m");
  pod.currentInitStartedAt = undefined;
  pod.currentInitReason = "ImagePullBackOff";
  const waiting = taskPodCompactLine(pod, now);
  assert.equal(waiting.slow, false);
  assert.equal(waiting.title, "agent-tools-copy: ImagePullBackOff");
});

test("formatLocalTimestamp", () => {
  const s = formatLocalTimestamp(d);
  assert.ok(s.length > 0);
  assert.ok(s.includes("UTC"));
});
