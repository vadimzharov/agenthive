// Task-related helper functions and constants for the UI (issue #406).

// Maximum instructions size: 64 KiB.
export const MAX_INSTRUCTIONS = 64 * 1024;

// Timeout options shown in the Run task dialog.
export const TIMEOUT_OPTIONS = [
  { label: "30 min", value: 1800 },
  { label: "60 min", value: 3600 },
  { label: "2 h", value: 7200 },
];

// Default timeout: 60 minutes.
export const DEFAULT_TIMEOUT = 3600;

export function taskSourceLabel(requestedBy) {
  return typeof requestedBy === "string" && requestedBy.startsWith("webhook:")
    ? "Started by webhook"
    : "";
}

// Task status colors for chips and badges.
export const STATUS_STYLES = {
  Queued: "bg-zinc-800 text-zinc-300",
  Running: "bg-emerald-950 text-emerald-300",
  Succeeded: "bg-teal-950 text-teal-300",
  Failed: "bg-red-950 text-red-300",
  Cancelled: "bg-amber-950 text-amber-300",
};

const chipLabel = (activeTask) => (activeTask.kind === "chat" ? "CHAT" : "TASK");

// Build the chip text from activeTask summary for the table/Hive.
// "TASK 12m" (running), "TASK 12m · 2 queued" (running + queued), "TASK 2 queued".
export function taskChipText(activeTask) {
  if (!activeTask) return null;
  const { status, startedAt, queuedCount } = activeTask;
  const label = chipLabel(activeTask);
  if (status === "Running" && startedAt) {
    const elapsed = Date.now() - new Date(startedAt).getTime();
    const mins = Math.floor(elapsed / 60000);
    const runningPart = mins < 1 ? `${label} <1m` : `${label} ${mins}m`;
    if (queuedCount > 0) return `${runningPart} · ${queuedCount} queued`;
    return runningPart;
  }
  if (status === "Running") {
    if (queuedCount > 0) return `${label} · ${queuedCount} queued`;
    return label;
  }
  if (queuedCount > 0) return `TASK ${queuedCount} queued`;
  return null;
}

// Short label for the narrower Hive hub. Keep the full detail in
// taskChipText for tables and accessible titles.
export function taskChipCompactText(activeTask) {
  if (!activeTask) return null;
  const { status, startedAt, queuedCount = 0 } = activeTask;
  const label = chipLabel(activeTask);
  if (status === "Running") {
    let duration = "";
    if (startedAt) {
      const mins = Math.max(0, Math.floor((Date.now() - new Date(startedAt).getTime()) / 60000));
      duration = mins < 1 ? "<1m" : mins < 60 ? `${mins}m` : `${Math.floor(mins / 60)}h`;
    }
    const running = duration ? `${label} ${duration}` : label;
    return queuedCount > 0 ? `${running} +${queuedCount}` : running;
  }
  return queuedCount > 0 ? `+${queuedCount} queued` : null;
}

// Names the running work in a sentence. Chat runs are in the task queue, but
// the user knows them as messages.
export function runningWork(activeTask) {
  return activeTask.kind === "chat" ? "the work on a Chat message" : `the running task “${activeTask.preview || "untitled"}”`;
}

// Disclosure shown only on an explicit restart confirmation when a task
// is currently running. Queued tasks remain persisted for after restart.
export function restartTaskWarning(activeTask) {
  if (activeTask?.status !== "Running") return null;
  const warning = `This cancels ${runningWork(activeTask)}.`;
  if (!(activeTask.queuedCount > 0)) return warning;
  const count = activeTask.queuedCount;
  return `${warning} ${count} queued task${count === 1 ? "" : "s"} ${count === 1 ? "stays" : "stay"} queued and ${count === 1 ? "runs" : "run"} after the restart.`;
}

// Validate instructions length (bytes). Returns error message or null.
export function validateInstructions(text) {
  const byteLen = new TextEncoder().encode(text).length;
  if (byteLen > MAX_INSTRUCTIONS) {
    return `Instructions must be ${MAX_INSTRUCTIONS / 1024} KiB or less (${byteLen} bytes)`;
  }
  return null;
}

// Format task status for display.
export function formatTaskStatus(status) {
  return status || "Unknown";
}

// Format task duration: "35m 29s" or "<1m".
export function formatTaskDuration(startedAt, completedAt) {
  if (!startedAt || !completedAt) return "";
  const ms = completedAt.getTime() - startedAt.getTime();
  if (ms < 60000) return "<1m";
  const totalSec = Math.floor(ms / 1000);
  const m = Math.floor(totalSec / 60);
  const s = totalSec % 60;
  const h = Math.floor(m / 60);
  if (h > 0) return `${h}h ${String(m % 60).padStart(2, "0")}m`;
  return s > 0 ? `${m}m ${s}s` : `${m}m`;
}

// Check which actions are enabled by phase.
export function taskActions(task, actions) {
  const a = { ...actions };
  if (!task) return a;
  const { status } = task;
  // Cancel is enabled for Queued and Running tasks.
  a.cancelEnabled = status === "Queued" || status === "Running";
  // View output is enabled for terminal tasks.
  a.outputEnabled = ["Succeeded", "Failed", "Cancelled"].includes(status);
  // Run again is enabled for finished tasks.
  a.runAgainEnabled = ["Succeeded", "Failed"].includes(status);
  return a;
}

// Remove ANSI escape sequences (colours, cursor moves) from agent CLI output,
// which the log view shows as plain text. The non-interactive CLIs still
// print colour codes, which would otherwise show up as stray "␛[0m".
// eslint-disable-next-line no-control-regex
const ANSI_RE = /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]/g;
export function stripAnsi(text) {
  return typeof text === "string" ? text.replace(ANSI_RE, "") : text;
}
