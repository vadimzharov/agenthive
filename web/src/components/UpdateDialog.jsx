import React, { useState } from "react";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { Checkbox } from "./ui/checkbox";
import { Button } from "./ui/button";
import { AlertTriangle } from "lucide-react";
import { api } from "../lib/api";
import { describeUpdate } from "../lib/utils";

// Shared single-agent update confirmation dialog used by both AgentPage
// and AgentsPage (InstanceTable). Contains the full warning text about
// pod restart behavior and buildkitd/registry immediate restart.
export function UpdateDialog({ open, onOpenChange, instance, onUpdated }) {
  const [pending, setPending] = useState(false);
  const [restart, setRestart] = useState(false);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState(false);

  // AgentPage renders this for every agent; an up-to-date agent has no
  // updateAvailable, and there's nothing to confirm.
  const ua = instance?.updateAvailable;
  if (!instance || !ua) return null;

  const reset = () => {
    setPending(false);
    setRestart(false);
    setError("");
    setSuccess(false);
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        if (!v) reset();
        onOpenChange(v);
      }}
    >
      <DialogContent>
        <DialogHeader title={`Update "${instance.spec.name}"?`} />
        <DialogBody>
          <p className="text-sm mb-2">
            {describeUpdate(ua)
              ? `This agent was ${describeUpdate(ua)}. Changes since its last apply:`
              : "Changed since this agent was last applied:"}
          </p>
          <ul className="mb-3 list-disc pl-5 text-sm text-muted-foreground">
            {ua.reasons.map((r, i) => (
              <li key={i}>{r}</li>
            ))}
          </ul>
          <p className="text-xs text-amber-300 mb-2">
            <AlertTriangle className="h-3.5 w-3.5 inline mr-1" />
            The agent's pod keeps running its current version until restarted (it will show Restart pending).
          </p>
          <p className="text-xs text-muted-foreground mb-2">
            buildkitd/registry will restart immediately if their spec changed.
          </p>
          {restart && instance?.activeTask?.status === "Running" && (
            <p className="text-xs text-amber-400 mb-2">
              Restarting cancels the running task &ldquo;{instance.activeTask.preview || "untitled"}&rdquo;.
              {instance.activeTask.queuedCount > 0 && ` ${instance.activeTask.queuedCount} queued task${instance.activeTask.queuedCount > 1 ? "s" : ""} stay${instance.activeTask.queuedCount === 1 ? "s" : ""} queued and run after the restart.`}
            </p>
          )}
          <label className="flex items-center gap-2 text-sm mb-1">
            <Checkbox checked={restart} onCheckedChange={(v) => setRestart(v === true)} />
            Also restart (ends its live session)
          </label>
          {success && <p className="text-sm text-emerald-400 mt-2">Updated — Restart pending</p>}
          {error && <p className="text-sm text-destructive mt-2">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={pending}>
            Cancel
          </Button>
          <Button
            type="button"
            onClick={async () => {
              setPending(true);
              setError("");
              try {
                await api.triggerInstanceUpdate(instance.spec.id, restart);
                if (restart) {
                  onOpenChange(false);
                  onUpdated?.();
                } else {
                  setSuccess(true);
                }
              } catch (err) {
                setError(err.message || "Update failed");
              } finally {
                setPending(false);
              }
            }}
            disabled={pending}
          >
            {pending ? "Updating…" : "Update"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
