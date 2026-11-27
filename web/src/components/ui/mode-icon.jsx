import React from "react";
import { Bot, ListChecks } from "lucide-react";
import { taskCompactLine, formatLocalTimestamp } from "../../lib/taskTimes";

export function ModeIcon({ instance }) {
  const isTask = instance.spec.mode === "task";
  const startedAt = isTask && instance.taskStartedAt ? new Date(instance.taskStartedAt) : null;
  const completedAt = isTask && instance.taskCompletedAt ? new Date(instance.taskCompletedAt) : null;

  let tooltip, ariaLabel;
  if (isTask) {
    const compact = taskCompactLine(startedAt, completedAt, instance.phase);
    const parts = [`One-shot task — ${instance.phase}`];
    if (startedAt) parts.push(`Started ${formatLocalTimestamp(startedAt)}`);
    if (completedAt) parts.push(`Finished ${formatLocalTimestamp(completedAt)}`);
    tooltip = parts.join("\n");
    ariaLabel = compact ? `One-shot task — ${instance.phase}, ${compact}` : `One-shot task — ${instance.phase}`;
  } else {
    tooltip = "Persistent agent";
    ariaLabel = "Persistent agent";
  }

  return (
    <span className="shrink-0 text-muted-foreground" role="img" title={tooltip} aria-label={ariaLabel}>
      {isTask ? <ListChecks className="h-3.5 w-3.5" /> : <Bot className="h-3.5 w-3.5" />}
    </span>
  );
}
