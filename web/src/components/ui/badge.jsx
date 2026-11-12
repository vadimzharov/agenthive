import React from "react";
import { cn } from "../../lib/utils";

const PHASE_STYLES = {
  Running: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-400",
  Provisioning: "bg-amber-500/15 text-amber-600 dark:text-amber-400",
  Degraded: "bg-red-500/15 text-red-600 dark:text-red-400",
  Unknown: "bg-red-500/15 text-red-600 dark:text-red-400",
  Deleting: "bg-slate-500/15 text-slate-600 dark:text-slate-400",
  // Task-mode-only terminal phases (a persistent instance never reports
  // either) -- without these, both fell through to the red "Unknown"
  // style, which reads as an error even for a task that finished fine.
  Succeeded: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-400",
  Failed: "bg-red-500/15 text-red-600 dark:text-red-400",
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
