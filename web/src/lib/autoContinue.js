// Auto-continue helpers for the tasks UI (issue #1309 PR 2).

// Minimum and maximum values for maxRounds.
export const AUTO_CONTINUE_MIN = 1;
export const AUTO_CONTINUE_MAX = 20;
export const AUTO_CONTINUE_DEFAULT = 10;

// Stop reason labels for display in the Tasks tab.
export const STOP_REASON_TEXTS = {
  "handoff": "handed off",
  "failed": "a round failed",
  "cancelled": "cancelled",
  "max-rounds": "reached the maximum without a handoff",
  "no-changes": "stopped after 3 rounds without changes",
  "no-session": "stopped: no session to continue",
};

// Returns the human-readable stop reason text, or the raw reason if unknown.
export function stopReasonText(reason) {
  return STOP_REASON_TEXTS[reason] || reason;
}

// Returns true when the stop reason indicates the work may be unfinished
// and the Continue button should be offered.
export function stopReasonMayBeUnfinished(reason) {
  return ["max-rounds", "no-changes", "no-session"].includes(reason);
}

// Builds the autoContinue field for a task request, or null when off.
// maxRounds is validated: must be an integer between 1 and 20.
// Returns null when enabled is false or maxRounds is invalid.
export function buildAutoContinue(enabled, maxRounds) {
  if (!enabled) return null;
  const n = Number(maxRounds);
  if (!Number.isInteger(n) || n < AUTO_CONTINUE_MIN || n > AUTO_CONTINUE_MAX) {
    return null;
  }
  return { maxRounds: n };
}

// Validates the maxRounds input. Returns an error message or null.
export function validateMaxRounds(value) {
  if (value === "" || value === null || value === undefined) {
    return "Maximum rounds is required";
  }
  const n = Number(value);
  if (!Number.isInteger(n)) {
    return "Must be a whole number";
  }
  if (n < AUTO_CONTINUE_MIN) {
    return `Minimum is ${AUTO_CONTINUE_MIN}`;
  }
  if (n > AUTO_CONTINUE_MAX) {
    return `Maximum is ${AUTO_CONTINUE_MAX}`;
  }
  return null;
}

// Formats a task's auto-continue status for the task list and details.
// Queued:  "Up to 10 rounds"
// Running: "Round 2 of 10"
// Ended:   "3 rounds, handed off"; null for a task that never started.
export function formatAutoContinueSummary(task) {
  if (!task?.autoContinue) return null;
  const { maxRounds, round, stopReason } = task.autoContinue;
  if (task.status === "Queued") return maxRounds === 1 ? "Up to 1 round" : `Up to ${maxRounds} rounds`;
  if (task.status === "Running") return `Round ${round || 1} of ${maxRounds}`;
  if (!task.startedAt) return null;
  const rounds = round > 1 ? `${round} rounds` : "1 round";
  return stopReason ? `${rounds}, ${stopReasonText(stopReason)}` : rounds;
}

// Formats the longest possible run, or null while maxRounds isn't valid.
export function longestRun(maxRounds, timeoutSeconds) {
  if (validateMaxRounds(maxRounds)) return null;
  const timeout = timeoutSeconds >= 3600 ? `${timeoutSeconds / 3600} h` : `${timeoutSeconds / 60} min`;
  return `${Number(maxRounds)} × ${timeout}`;
}

// Checks if the agent definition supports auto-continue (has task sessions).
export function agentSupportsAutoContinue(definition) {
  return definition?.canContinue === true;
}

// Prefills autoContinue from a previous task's request.
export function prefillAutoContinue(task) {
  if (task?.autoContinue) {
    return { enabled: true, maxRounds: task.autoContinue.maxRounds };
  }
  return { enabled: false, maxRounds: AUTO_CONTINUE_DEFAULT };
}
