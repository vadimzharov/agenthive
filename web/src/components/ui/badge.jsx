import React from "react";
import { cn } from "../../lib/utils";

export function Badge({ className, children, ...props }) {
  return (
    <span
      className={cn(
        "inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-medium",
        className
      )}
      {...props}
    >
      {children}
    </span>
  );
}

export function HeaderPill({ className, children, ...props }) {
  return (
    <span
      className={cn(
        "inline-flex h-5 items-center gap-1 shrink-0 rounded-full border px-2 leading-none text-xs font-medium",
        className
      )}
      {...props}
    >
      {children}
    </span>
  );
}

const PHASE_STYLES = {
  Running: "border-emerald-500/40 bg-emerald-950 text-emerald-300",
  Provisioning: "border-sky-500/40 bg-sky-950 text-sky-300",
  // An accepted change still being applied (issue #147).
  Updating: "border-indigo-500/40 bg-indigo-950 text-indigo-300",
  Degraded: "border-amber-500/40 bg-amber-950 text-amber-300",
  Unknown: "border-red-500/40 bg-red-950 text-red-300",
  Deleting: "border-zinc-500/40 bg-zinc-800 text-zinc-300",
  // Task-mode-only terminal phases (a persistent instance never reports
  // either) -- without these, both fell through to the red "Unknown"
  // style, which reads as an error even for a task that finished fine.
  Succeeded: "border-teal-500/40 bg-teal-950 text-teal-300",
  Failed: "border-red-500/40 bg-red-950 text-red-300",
  // Stop/start lifecycle phases (issue #220).
  Stopping: "border-amber-500/40 bg-amber-950 text-amber-300",
  Stopped: "border-zinc-500/40 bg-zinc-800 text-zinc-400",
  Starting: "border-amber-500/40 bg-amber-950 text-amber-300",
  // Stopped for a backup download (issue #1076).
  BackingUp: "border-violet-500/40 bg-violet-950 text-violet-300",
  NotDeployed: "border-dashed border-zinc-500 bg-zinc-900 text-zinc-300",
  OnHold: "border-amber-500/40 bg-amber-950 text-amber-300",
};

const PHASE_LABELS = { BackingUp: "Backing up", NotDeployed: "Not deployed", OnHold: "On hold" };

export function PhaseBadge({ phase, title, className }) {
  return (
    <HeaderPill
      title={title}
      className={cn(
        PHASE_STYLES[phase] || PHASE_STYLES.Unknown,
        className
      )}
    >
      {PHASE_LABELS[phase] || phase}
    </HeaderPill>
  );
}
