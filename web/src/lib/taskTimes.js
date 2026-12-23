// Format a Date as a local time string: "2026-11-27 14:02:11"
// (full date, time with seconds, no time zone — the browser's local time).
export function formatLocalTime(d) {
  if (!(d instanceof Date) || Number.isNaN(d.getTime())) return "";
  const pad = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

// Format a Date as a full local timestamp with time zone for tooltips:
// "2026-11-27 14:02:11 UTC+03"
export function formatLocalTimestamp(d) {
  if (!(d instanceof Date) || Number.isNaN(d.getTime())) return "";
  const tz = d.toLocaleTimeString("en-US", { timeZoneName: "short" });
  // Extract just the time zone abbreviation from the end.
  const tzMatch = tz.match(/([A-Z]{2,})$/);
  const tzAbbr = tzMatch ? tzMatch[1] : "";
  return `${formatLocalTime(d)} ${tzAbbr}`;
}

// Format a Date as a short time: "14:02"
export function formatShortTime(d) {
  if (!(d instanceof Date) || Number.isNaN(d.getTime())) return "";
  const pad = (n) => String(n).padStart(2, "0");
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// Format a duration in milliseconds as a human-readable string:
// "<1m", "35m 29s", "1h 02m", "2h 15m"
// When running (no end), the caller should pass a live elapsed ms.
export function formatDuration(ms) {
  if (ms == null || ms < 0) return "";
  const totalSec = Math.floor(ms / 1000);
  if (totalSec < 60) return totalSec < 1 ? "<1m" : `${totalSec}s`;
  const h = Math.floor(totalSec / 3600);
  const m = Math.floor((totalSec % 3600) / 60);
  const s = totalSec % 60;
  if (h === 0) return m < 60 ? `${m}m${s > 0 ? ` ${s}s` : ""}` : `${m}m`;
  return `${h}h ${String(m).padStart(2, "0")}m`;
}

// Build the summary string for a finished task:
// "Started 2026-11-27 14:02:11 · Finished 14:37:40 · 35m 29s · Succeeded"
// If taskStartedAt is missing (old task), shows end and duration only.
export function taskSummary(startedAt, completedAt, taskStatus) {
  const parts = [];
  if (startedAt) {
    parts.push(`Started ${formatLocalTime(startedAt)}`);
  }
  if (completedAt) {
    parts.push(`Finished ${formatShortTime(completedAt)}`);
  }
  if (startedAt && completedAt) {
    const dur = formatDuration(completedAt.getTime() - startedAt.getTime());
    if (dur) parts.push(dur);
  }
  if (taskStatus) {
    parts.push(taskStatus);
  }
  return parts.join(" · ");
}

// Build the compact table line for a task:
// "ran 14:02 → 14:37 (35m)" or "started 14:02 · 12m elapsed"
export function taskCompactLine(startedAt, completedAt, taskStatus) {
  if (!startedAt && !completedAt) return "";
  if (startedAt && completedAt) {
    const dur = formatDuration(completedAt.getTime() - startedAt.getTime());
    return `ran ${formatShortTime(startedAt)} → ${formatShortTime(completedAt)} (${dur})`;
  }
  if (startedAt) {
    const elapsed = formatDuration(Date.now() - startedAt.getTime());
    return `started ${formatShortTime(startedAt)} · ${elapsed} elapsed`;
  }
  if (completedAt) {
    return `finished ${formatShortTime(completedAt)}`;
  }
  return "";
}

// Build the compact line and hover details while a task pod is in init.
// Slow init is strictly more than five minutes from the container start.
export function taskPodCompactLine(taskPod, now = Date.now()) {
  if (!taskPod?.createdAt) return null;
  const createdAt = new Date(taskPod.createdAt).getTime();
  if (Number.isNaN(createdAt)) return null;
  const line = `starting · init ${taskPod.initContainersDone}/${taskPod.initContainersTotal} · ${formatDuration(now - createdAt)}`;
  const currentInitStartedAt = taskPod.currentInitStartedAt ? new Date(taskPod.currentInitStartedAt).getTime() : NaN;
  const initElapsed = Number.isNaN(currentInitStartedAt) ? null : now - currentInitStartedAt;
  const slow = initElapsed != null && initElapsed > 5 * 60 * 1000;
  const currentInit = taskPod.currentInitContainer || "";
  const reason = taskPod.currentInitReason || "";
  const title = [currentInit, reason].filter(Boolean).join(": ");
  return {
    line,
    title,
    slow,
    warning: slow ? `${currentInit || "Current init container"} running for ${formatDuration(initElapsed)}` : "",
  };
}
