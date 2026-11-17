import React from "react";
import { Check, CircleDashed, Loader2, X, Minus } from "lucide-react";
import { PhaseBadge } from "./ui/badge";
import { cn } from "../lib/utils";

// Progress of an instance's latest apply and its conditions, as the
// AgentInstance controller records them (issue #141, the progress half of
// #42): `steps` and `conditions` on the instance.

const STEP_ICON = {
  Pending: <CircleDashed className="h-3.5 w-3.5 text-muted-foreground" />,
  Running: <Loader2 className="h-3.5 w-3.5 animate-spin text-sky-400" />,
  Done: <Check className="h-3.5 w-3.5 text-emerald-400" />,
  Failed: <X className="h-3.5 w-3.5 text-red-400" />,
  Skipped: <Minus className="h-3.5 w-3.5 text-muted-foreground/60" />,
};

function duration(step) {
  if (!step.startedAt || !step.finishedAt) return "";
  const ms = new Date(step.finishedAt) - new Date(step.startedAt);
  return ms < 1000 ? "<1s" : `${Math.round(ms / 1000)}s`;
}

// "Helm release (4/7)": the step in progress (or the one that failed), and
// where it is among the steps that apply. Empty when nothing is going on.
export function stepSummary(inst) {
  const steps = (inst?.steps || []).filter((s) => s.state !== "Skipped");
  const idx = steps.findIndex((s) => s.state === "Running" || s.state === "Failed");
  if (idx < 0) return "";
  const s = steps[idx];
  return `${s.state === "Failed" ? "Failed at" : "Step"}: ${s.name} (${idx + 1}/${steps.length})`;
}

export function hasRunningStep(inst) {
  return (inst?.steps || []).some((s) => s.state === "Running");
}

export function StepList({ steps, compact = false }) {
  if (!steps?.length) return null;
  return (
    <ol className={cn("space-y-1", compact ? "text-xs" : "text-sm")}>
      {steps.map((s) => (
        <li key={s.name} className={cn("flex items-start gap-2", s.state === "Skipped" && "text-muted-foreground/60")}>
          <span className="mt-0.5 shrink-0">{STEP_ICON[s.state] || STEP_ICON.Pending}</span>
          <span className="flex-1">
            {s.name}
            {s.state === "Skipped" && <span className="ml-1.5 text-xs">(not needed)</span>}
            {s.error && <span className="block text-xs text-destructive break-words">{s.error}</span>}
          </span>
          {!compact && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">{duration(s)}</span>}
        </li>
      ))}
    </ol>
  );
}

// Full status view: the agent page's Status tab.
export function InstanceStatusPanel({ instance }) {
  const conditions = instance.conditions || [];
  return (
    <div className="h-full overflow-y-auto">
      <div className="max-w-3xl mx-auto px-8 py-6 space-y-6">
        <section>
          <div className="flex items-center gap-3">
            <PhaseBadge phase={instance.phase} />
            <span className="text-sm text-muted-foreground">{instance.message}</span>
          </div>
          {instance.applyError && (
            <p className="mt-3 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive break-words">
              The last change failed to apply (AgentHive keeps retrying; edit the instance to fix it): {instance.applyError}
            </p>
          )}
        </section>

        <section>
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground">Latest change</h3>
          {instance.steps?.length ? (
            <StepList steps={instance.steps} />
          ) : (
            <p className="text-sm text-muted-foreground">No change applied since AgentHive started tracking steps.</p>
          )}
        </section>

        {conditions.length > 0 && (
          <section>
            <h3 className="mb-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground">Conditions</h3>
            <table className="w-full text-sm">
              <tbody>
                {conditions.map((c) => (
                  <tr key={c.type} className="border-t border-border align-top">
                    <td className="py-1.5 pr-4 font-medium">{c.type}</td>
                    <td className={cn("py-1.5 pr-4", c.status === "True" ? "text-emerald-400" : "text-amber-300")}>{c.status}</td>
                    <td className="py-1.5 pr-4 text-muted-foreground">{c.reason}</td>
                    <td className="py-1.5 text-muted-foreground break-words">{c.message}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </section>
        )}
      </div>
    </div>
  );
}
