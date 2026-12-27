import test from "node:test";
import assert from "node:assert/strict";
import {
  buildAutoContinue,
  validateMaxRounds,
  stopReasonText,
  stopReasonMayBeUnfinished,
  formatAutoContinueSummary,
  longestRun,
  agentSupportsAutoContinue,
  prefillAutoContinue,
  AUTO_CONTINUE_MIN,
  AUTO_CONTINUE_MAX,
  AUTO_CONTINUE_DEFAULT,
} from "./autoContinue.js";

test("constants", () => {
  assert.equal(AUTO_CONTINUE_MIN, 1);
  assert.equal(AUTO_CONTINUE_MAX, 20);
  assert.equal(AUTO_CONTINUE_DEFAULT, 10);
});

test("buildAutoContinue: off returns null", () => {
  assert.equal(buildAutoContinue(false, 10), null);
});

test("buildAutoContinue: on with valid maxRounds", () => {
  assert.deepEqual(buildAutoContinue(true, 10), { maxRounds: 10 });
  assert.deepEqual(buildAutoContinue(true, 1), { maxRounds: 1 });
  assert.deepEqual(buildAutoContinue(true, 20), { maxRounds: 20 });
});

test("buildAutoContinue: out of range returns null", () => {
  assert.equal(buildAutoContinue(true, 0), null);
  assert.equal(buildAutoContinue(true, 21), null);
  assert.equal(buildAutoContinue(true, -1), null);
});

test("buildAutoContinue: non-integer returns null", () => {
  assert.equal(buildAutoContinue(true, 1.5), null);
  assert.equal(buildAutoContinue(true, "abc"), null);
  assert.equal(buildAutoContinue(true, ""), null);
});

test("validateMaxRounds: valid values", () => {
  assert.equal(validateMaxRounds(1), null);
  assert.equal(validateMaxRounds(10), null);
  assert.equal(validateMaxRounds(20), null);
  assert.equal(validateMaxRounds("10"), null);
});

test("validateMaxRounds: empty and null", () => {
  assert.equal(validateMaxRounds(""), "Maximum rounds is required");
  assert.equal(validateMaxRounds(null), "Maximum rounds is required");
  assert.equal(validateMaxRounds(undefined), "Maximum rounds is required");
});

test("validateMaxRounds: out of range", () => {
  assert.equal(validateMaxRounds(0), "Minimum is 1");
  assert.equal(validateMaxRounds(21), "Maximum is 20");
  assert.equal(validateMaxRounds(-5), "Minimum is 1");
});

test("validateMaxRounds: non-integer", () => {
  assert.equal(validateMaxRounds(1.5), "Must be a whole number");
  assert.equal(validateMaxRounds("abc"), "Must be a whole number");
});

test("stopReasonText: known reasons", () => {
  assert.equal(stopReasonText("handoff"), "handed off");
  assert.equal(stopReasonText("failed"), "a round failed");
  assert.equal(stopReasonText("cancelled"), "cancelled");
  assert.equal(stopReasonText("max-rounds"), "reached the maximum without a handoff");
  assert.equal(stopReasonText("no-changes"), "stopped after 3 rounds without changes");
  assert.equal(stopReasonText("no-session"), "stopped: no session to continue");
});

test("stopReasonText: unknown reason passes through", () => {
  assert.equal(stopReasonText("unknown-reason"), "unknown-reason");
  assert.equal(stopReasonText(""), "");
});

test("stopReasonMayBeUnfinished", () => {
  assert.equal(stopReasonMayBeUnfinished("max-rounds"), true);
  assert.equal(stopReasonMayBeUnfinished("no-changes"), true);
  assert.equal(stopReasonMayBeUnfinished("no-session"), true);
  assert.equal(stopReasonMayBeUnfinished("handoff"), false);
  assert.equal(stopReasonMayBeUnfinished("failed"), false);
  assert.equal(stopReasonMayBeUnfinished("cancelled"), false);
});

test("formatAutoContinueSummary: running task", () => {
  assert.equal(
    formatAutoContinueSummary({ status: "Running", startedAt: "2026-12-27T00:00:00Z", autoContinue: { maxRounds: 10, round: 2 } }),
    "Round 2 of 10"
  );
  assert.equal(
    formatAutoContinueSummary({ status: "Running", startedAt: "2026-12-27T00:00:00Z", autoContinue: { maxRounds: 5, round: 1 } }),
    "Round 1 of 5"
  );
});

test("formatAutoContinueSummary: ended task", () => {
  assert.equal(
    formatAutoContinueSummary({ status: "Succeeded", startedAt: "2026-12-27T00:00:00Z", autoContinue: { maxRounds: 10, round: 3, stopReason: "handoff" } }),
    "3 rounds, handed off"
  );
  assert.equal(
    formatAutoContinueSummary({ status: "Failed", startedAt: "2026-12-27T00:00:00Z", autoContinue: { maxRounds: 10, round: 1, stopReason: "failed" } }),
    "1 round, a round failed"
  );
  assert.equal(
    formatAutoContinueSummary({ status: "Succeeded", startedAt: "2026-12-27T00:00:00Z", autoContinue: { maxRounds: 20, round: 20, stopReason: "max-rounds" } }),
    "20 rounds, reached the maximum without a handoff"
  );
  assert.equal(
    formatAutoContinueSummary({ status: "Succeeded", startedAt: "2026-12-27T00:00:00Z", autoContinue: { maxRounds: 10, round: 5, stopReason: "no-changes" } }),
    "5 rounds, stopped after 3 rounds without changes"
  );
  assert.equal(
    formatAutoContinueSummary({ status: "Failed", startedAt: "2026-12-27T00:00:00Z", autoContinue: { maxRounds: 10, round: 2, stopReason: "unknown-x" } }),
    "2 rounds, unknown-x"
  );
});

test("formatAutoContinueSummary: no autoContinue", () => {
  assert.equal(formatAutoContinueSummary(null), null);
  assert.equal(formatAutoContinueSummary({ status: "Running" }), null);
});

test("formatAutoContinueSummary: queued, never started, no reason yet", () => {
  assert.equal(formatAutoContinueSummary({ status: "Queued", autoContinue: { maxRounds: 10, round: 1 } }), "Up to 10 rounds");
  assert.equal(formatAutoContinueSummary({ status: "Queued", autoContinue: { maxRounds: 1, round: 1 } }), "Up to 1 round");
  assert.equal(formatAutoContinueSummary({ status: "Cancelled", autoContinue: { maxRounds: 10, round: 1, stopReason: "cancelled" } }), null);
  assert.equal(formatAutoContinueSummary({ status: "Succeeded", startedAt: "2026-12-27T00:00:00Z", autoContinue: { maxRounds: 10, round: 2 } }), "2 rounds");
});

test("longestRun", () => {
  assert.equal(longestRun(10, 3600), "10 × 1 h");
  assert.equal(longestRun("3", 1800), "3 × 30 min");
  for (const value of ["", 0, 21, "1.5"]) assert.equal(longestRun(value, 3600), null);
});

test("agentSupportsAutoContinue", () => {
  assert.equal(agentSupportsAutoContinue({ canContinue: true }), true);
  assert.equal(agentSupportsAutoContinue({ canContinue: false }), false);
  assert.equal(agentSupportsAutoContinue({}), false);
  assert.equal(agentSupportsAutoContinue(null), false);
  assert.equal(agentSupportsAutoContinue(undefined), false);
});

test("prefillAutoContinue: from task with autoContinue", () => {
  assert.deepEqual(
    prefillAutoContinue({ autoContinue: { maxRounds: 7 } }),
    { enabled: true, maxRounds: 7 }
  );
});

test("prefillAutoContinue: from task without autoContinue", () => {
  assert.deepEqual(
    prefillAutoContinue({}),
    { enabled: false, maxRounds: AUTO_CONTINUE_DEFAULT }
  );
  assert.deepEqual(
    prefillAutoContinue(null),
    { enabled: false, maxRounds: AUTO_CONTINUE_DEFAULT }
  );
});
