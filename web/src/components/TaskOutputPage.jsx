import React from "react";
import { ArrowLeft } from "lucide-react";
import { Button } from "./ui/button";
import { PhaseBadge } from "./ui/badge";

// Shows a task-mode instance's captured output (see StoredSpec.TaskOutput's
// doc comment in internal/instances/types.go) -- the one-shot counterpart
// to AgentTerminalPage.jsx's embedded ttyd terminal, for an instance that
// has no persistent UI to embed at all. Not full-bleed like that page:
// this is just text, not an iframe that wants the whole viewport.
export function TaskOutputPage({ instance, loading, onBack }) {
  if (loading) {
    return <p className="text-sm text-muted-foreground">Loading…</p>;
  }

  if (!instance) {
    return (
      <div>
        <p className="text-sm text-destructive mb-4">This instance no longer exists.</p>
        <Button variant="secondary" onClick={onBack}>
          <ArrowLeft className="h-4 w-4" /> Back to Agents
        </Button>
      </div>
    );
  }

  const name = instance.spec.name;
  const isRunning = instance.taskStatus === "Running" || !instance.taskStatus;

  return (
    <div>
      <div className="flex items-center gap-3 mb-4">
        <Button variant="ghost" size="sm" onClick={onBack}>
          <ArrowLeft className="h-3.5 w-3.5" /> Agents
        </Button>
        <span className="font-medium text-sm">{name}</span>
        <PhaseBadge phase={instance.phase} title={instance.message || ""} />
      </div>

      <p className="text-sm text-muted-foreground mb-3">
        <span className="font-medium text-foreground">Instructions:</span> {instance.spec.taskInstructions}
      </p>

      {isRunning ? (
        <p className="text-sm text-muted-foreground">
          Still running -- output is only captured once the task finishes (checked every 30s).
        </p>
      ) : instance.taskOutput ? (
        <pre className="whitespace-pre-wrap rounded-md border border-border bg-muted/30 p-4 text-xs font-mono max-h-[70vh] overflow-y-auto">
          {instance.taskOutput}
        </pre>
      ) : (
        <p className="text-sm text-muted-foreground">
          Task {instance.taskStatus === "Failed" ? "failed" : "finished"}, but no output was captured (its pod's log
          may already be gone -- check <code>kubectl describe job/task-run -n {name}</code> for anything Kubernetes
          itself recorded).
        </p>
      )}
    </div>
  );
}
