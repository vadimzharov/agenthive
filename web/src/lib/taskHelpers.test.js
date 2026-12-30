import { test } from "node:test";
import strict from "node:assert/strict";
import { runningWork, taskChipText, taskChipCompactText, restartTaskWarning, validateInstructions, MAX_INSTRUCTIONS, TIMEOUT_OPTIONS, DEFAULT_TIMEOUT, taskActions, formatTaskDuration, STATUS_STYLES, stripAnsi, taskSourceLabel } from "./taskHelpers.js";

test("task source identifies webhook-started tasks", () => {
  strict.equal(taskSourceLabel("webhook: deploy-hook"), "Started by webhook");
  strict.equal(taskSourceLabel("local:admin"), "");
});

test("taskChipText: running task with elapsed time", () => {
  const startedAt = new Date(Date.now() - 12 * 60 * 1000).toISOString();
  const chip = taskChipText({ status: "Running", startedAt, queuedCount: 0 });
  strict.equal(chip, "TASK 12m");
});

test("taskChipText: running task less than 1 minute", () => {
  const startedAt = new Date(Date.now() - 30 * 1000).toISOString();
  const chip = taskChipText({ status: "Running", startedAt, queuedCount: 0 });
  strict.equal(chip, "TASK <1m");
});

test("taskChipText: running task without startedAt", () => {
  const chip = taskChipText({ status: "Running", startedAt: null, queuedCount: 0 });
  strict.equal(chip, "TASK");
});

test("taskChipText: queued tasks", () => {
  const chip = taskChipText({ status: "Queued", startedAt: null, queuedCount: 2 });
  strict.equal(chip, "TASK 2 queued");
});

test("taskChipText: running with queued", () => {
  const startedAt = new Date(Date.now() - 12 * 60 * 1000).toISOString();
  const chip = taskChipText({ status: "Running", startedAt, queuedCount: 2 });
  strict.equal(chip, "TASK 12m · 2 queued");
});

test("the chip names a running chat message", () => {
  const startedAt = new Date(Date.now() - 12 * 60 * 1000).toISOString();
  strict.equal(taskChipText({ kind: "chat", status: "Running", startedAt, queuedCount: 2 }), "CHAT 12m · 2 queued");
  strict.equal(taskChipCompactText({ kind: "chat", status: "Running", startedAt, queuedCount: 0 }), "CHAT 12m");
});

test("taskChipText: no active task", () => {
  strict.equal(taskChipText(null), null);
  strict.equal(taskChipText({}), null);
});

test("taskChipCompactText: running labels stay compact and retain queue count", () => {
  strict.equal(taskChipCompactText({ status: "Running", startedAt: new Date(Date.now() - 30_000).toISOString(), queuedCount: 0 }), "TASK <1m");
  strict.equal(taskChipCompactText({ status: "Running", startedAt: new Date(Date.now() - 123 * 60 * 60_000).toISOString(), queuedCount: 12 }), "TASK 123h +12");
  strict.equal(taskChipCompactText({ status: "Running", startedAt: null, queuedCount: 123 }), "TASK +123");
  strict.equal(taskChipCompactText({ status: "Running", queuedCount: 0 }), "TASK");
});

test("taskChipCompactText: queued-only and empty summaries", () => {
  strict.equal(taskChipCompactText({ status: "Queued", queuedCount: 12 }), "+12 queued");
  strict.equal(taskChipCompactText({ status: "Succeeded", queuedCount: 0 }), null);
  strict.equal(taskChipCompactText(null), null);
});

test("restartTaskWarning discloses cancellation and queued-task behavior only for running work", () => {
  strict.equal(restartTaskWarning({ status: "Running", preview: "Build image", queuedCount: 2 }), "This cancels the running task “Build image”. 2 queued tasks stay queued and run after the restart.");
  strict.equal(restartTaskWarning({ status: "Running", queuedCount: 1 }), "This cancels the running task “untitled”. 1 queued task stays queued and runs after the restart.");
  strict.equal(restartTaskWarning({ status: "Queued", queuedCount: 1 }), null);
  strict.equal(restartTaskWarning(null), null);
  strict.equal(restartTaskWarning({ kind: "chat", status: "Running", preview: "Chat message" }), "This cancels the work on a Chat message.");
  strict.equal(runningWork({ preview: "Build" }), "the running task “Build”");
});

test("validateInstructions: under limit", () => {
  strict.equal(validateInstructions("hello"), null);
});

test("validateInstructions: at limit", () => {
  const text = "a".repeat(MAX_INSTRUCTIONS);
  strict.equal(validateInstructions(text), null);
});

test("validateInstructions: over limit", () => {
  const text = "a".repeat(MAX_INSTRUCTIONS + 1);
  strict.ok(validateInstructions(text).includes("64 KiB"));
});

test("validateInstructions: multi-byte characters pass", () => {
  // 30 000 × "é" = 60 000 bytes (UTF-8), under 64 KiB
  strict.equal(validateInstructions("é".repeat(30_000)), null);
});

test("validateInstructions: multi-byte characters fail", () => {
  // 40 000 × "é" = 80 000 bytes (UTF-8), over 64 KiB
  strict.ok(validateInstructions("é".repeat(40_000)).includes("64 KiB"));
});

test("TIMEOUT_OPTIONS: has expected values", () => {
  strict.equal(TIMEOUT_OPTIONS.length, 3);
  strict.equal(TIMEOUT_OPTIONS[0].value, 1800);
  strict.equal(TIMEOUT_OPTIONS[1].value, 3600);
  strict.equal(TIMEOUT_OPTIONS[2].value, 7200);
});

test("DEFAULT_TIMEOUT: 60 minutes", () => {
  strict.equal(DEFAULT_TIMEOUT, 3600);
});

test("taskActions: cancel enabled for Running", () => {
  const a = taskActions({ status: "Running" }, {});
  strict.equal(a.cancelEnabled, true);
});

test("taskActions: cancel enabled for Queued", () => {
  const a = taskActions({ status: "Queued" }, {});
  strict.equal(a.cancelEnabled, true);
});

test("taskActions: output enabled for Succeeded", () => {
  const a = taskActions({ status: "Succeeded" }, {});
  strict.equal(a.outputEnabled, true);
});

test("taskActions: run again enabled for Failed", () => {
  const a = taskActions({ status: "Failed" }, {});
  strict.equal(a.runAgainEnabled, true);
});

test("taskActions: no actions for null task", () => {
  const a = taskActions(null, {});
  strict.equal(a.cancelEnabled, undefined);
});

test("formatTaskDuration: basic duration", () => {
  const start = new Date("2026-01-01T10:00:00Z");
  const end = new Date("2026-01-01T10:35:29Z");
  strict.equal(formatTaskDuration(start, end), "35m 29s");
});

test("formatTaskDuration: hour and minutes", () => {
  const start = new Date("2026-01-01T10:00:00Z");
  const end = new Date("2026-01-01T12:05:00Z");
  strict.equal(formatTaskDuration(start, end), "2h 05m");
});

test("formatTaskDuration: less than a minute", () => {
  const start = new Date("2026-01-01T10:00:00Z");
  const end = new Date("2026-01-01T10:00:30Z");
  strict.equal(formatTaskDuration(start, end), "<1m");
});

test("formatTaskDuration: missing dates", () => {
  strict.equal(formatTaskDuration(null, new Date()), "");
  strict.equal(formatTaskDuration(new Date(), null), "");
});

test("STATUS_STYLES: has all status colors", () => {
  strict.ok(STATUS_STYLES.Queued);
  strict.ok(STATUS_STYLES.Running);
  strict.ok(STATUS_STYLES.Succeeded);
  strict.ok(STATUS_STYLES.Failed);
  strict.ok(STATUS_STYLES.Cancelled);
});

test("stripAnsi removes colour, OSC and lone escape sequences", () => {
  strict.equal(stripAnsi("\x1b[0m\n> build · hybrid\n\x1b[0m$ \x1b[0mls"), "\n> build · hybrid\n$ ls");
  strict.equal(stripAnsi("\x1b[1;32mok\x1b[39m"), "ok");
  strict.equal(stripAnsi("\x1b]0;title\x07text"), "text");
  strict.equal(stripAnsi("plain"), "plain");
  strict.equal(stripAnsi(""), "");
});
