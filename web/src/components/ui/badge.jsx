import React from "react";
import { ListChecks } from "lucide-react";
import { cn } from "../../lib/utils";
import { taskCompactLine, formatLocalTimestamp } from "../../lib/taskTimes";

const PHASE_STYLES = {
  Running: "bg-emerald-950 text-emerald-300",
  Provisioning: "bg-sky-950 text-sky-300",
  // An accepted change still being applied (issue #147).
  Updating: "bg-indigo-950 text-indigo-300",
  Degraded: "bg-amber-950 text-amber-300",
  Unknown: "bg-red-950 text-red-300",
  Deleting: "bg-zinc-800 text-zinc-300",
  // Task-mode-only terminal phases (a persistent instance never reports
  // either) -- without these, both fell through to the red "Unknown"
  // style, which reads as an error even for a task that finished fine.
  Succeeded: "bg-teal-950 text-teal-300",
  Failed: "bg-red-950 text-red-300",
};

export function PhaseBadge({ phase, title }) {
  return (
    <span
      title={title}
      className={cn(
        "inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-medium",
        PHASE_STYLES[phase] || PHASE_STYLES.Unknown
      )}
    >
      {phase}
    </span>
  );
}

// TaskBadge: neutral mode marker for task-mode instances.
// Does NOT encode status — the PhaseBadge next to it carries that.
// Tooltip includes task timing info when available.
export function TaskBadge({ phase, taskStartedAt, taskCompletedAt }) {
  const startedAt = taskStartedAt ? new Date(taskStartedAt) : null;
  const completedAt = taskCompletedAt ? new Date(taskCompletedAt) : null;
  const compact = taskCompactLine(startedAt, completedAt, phase);
  const tooltipParts = [`One-shot task — ${phase}`];
  if (startedAt) {
    tooltipParts.push(`Started ${formatLocalTimestamp(startedAt)}`);
  }
  if (completedAt) {
    tooltipParts.push(`Finished ${formatLocalTimestamp(completedAt)}`);
  }
  const tooltip = tooltipParts.join("\n");
  const ariaLabel = compact ? `One-shot task — ${phase}, ${compact}` : `One-shot task — ${phase}`;
  return (
    <span
      title={tooltip}
      aria-label={ariaLabel}
      className="inline-flex items-center gap-1 whitespace-nowrap rounded-full border border-border px-2.5 py-0.5 text-xs font-medium text-muted-foreground"
    >
      <ListChecks className="h-3 w-3" /> Task
    </span>
  );
}
