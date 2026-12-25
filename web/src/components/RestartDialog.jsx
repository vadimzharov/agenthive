import React, { useEffect, useState } from "react";
import { RotateCw } from "lucide-react";
import { Button } from "./ui/button";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { cn } from "../lib/utils";
import { api } from "../lib/api";
import { restartTaskWarning } from "../lib/taskHelpers";
import { OpencodeUpgradeWarning } from "./OpencodeUpgradeWarning.jsx";

// Issue #48: an edit that only changes what a pod reads at startup
// (credentials, passwords, configs) doesn't restart it -- the server
// reports `restartPending` (+ `pendingReasons`) instead, and the admin
// restarts from this badge when convenient. `restarting` (a rollout in
// progress) wins over pending: the old pod is still around until the
// new one replaces it.
export function RestartBadge({ inst, onRestart, compact = false }) {
  if (inst.restarting) {
    return (
      <span
        className={cn(
          "inline-flex items-center gap-1 whitespace-nowrap rounded-full bg-sky-950 text-sky-300 font-medium",
          compact ? "px-1.5 py-0.5 text-[9px]" : "px-2.5 py-0.5 text-xs"
        )}
        title="Rolling out new pods"
      >
        <RotateCw className={cn("animate-spin", compact ? "h-2.5 w-2.5" : "h-3 w-3")} /> Restarting…
      </span>
    );
  }
  if (!inst.restartPending) return null;
  return (
    <button
      type="button"
      onClick={(e) => {
        // The Hive hub sits inside a clickable cluster (opens Edit).
        e.stopPropagation();
        onRestart(inst);
      }}
      className={cn(
        "inline-flex items-center gap-1 whitespace-nowrap rounded-full bg-amber-950 text-amber-300 font-medium hover:bg-amber-900",
        compact ? "px-1.5 py-0.5 text-[9px]" : "px-2.5 py-0.5 text-xs"
      )}
      aria-label="Restart pending"
      title={(inst.pendingReasons || []).join("\n") + "\nClick to restart"}
    >
      {/* The Hive hub hex only has room for one short word. */}
      <RotateCw className={compact ? "h-2.5 w-2.5" : "h-3 w-3"} /> {compact ? "Restart" : "Restart pending"}
    </button>
  );
}

// Confirm dialog behind the badge: what changed, what a restart costs,
// and the button that triggers POST /api/instances/<name>/restart.
// fallbackReason: human-readable explanation when falling back from a
// process restart (e.g. "This agent needs one full restart to get quick restarts.").
export function RestartDialog({ instance, onOpenChange, onRestarted, fallbackReason, onBackUp }) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const open = !!instance;

  useEffect(() => {
    if (open) setError("");
  }, [open]);

  async function handleRestart() {
    setPending(true);
    setError("");
    try {
      await api.restartInstance(instance.spec.id);
      onOpenChange(false);
      await onRestarted();
    } catch (err) {
      setError(err.message);
    } finally {
      setPending(false);
    }
  }

  const reasons = instance?.pendingReasons || [];
  return (
    <Dialog open={open} onOpenChange={(v) => !pending && onOpenChange(v)}>
      <DialogContent>
        <DialogHeader title={instance ? `Restart "${instance.spec.name}"?` : ""} />
        <DialogBody>
          <OpencodeUpgradeWarning change={instance?.agentImageChange} onBackUp={onBackUp} />
          {fallbackReason && (
            <p className="text-sm text-muted-foreground mb-2">{fallbackReason}</p>
          )}
          {reasons.length > 0 && (
            <>
              <p className="text-sm mb-1">Saved but not applied yet:</p>
              <ul className="mb-3 list-disc pl-5 text-sm text-muted-foreground">
                {reasons.map((r) => (
                  <li key={r}>{r}</li>
                ))}
              </ul>
            </>
          )}
          <p className="text-sm text-amber-300 mb-2">
            Restarting replaces the {instance?.spec.agentType || "agent"} pod: the running terminal/tmux session and
            any agent work in progress will end. Files in the workspace are kept.
          </p>
          {restartTaskWarning(instance?.activeTask) && (
            <p className="text-sm text-amber-400 mb-2">
              {restartTaskWarning(instance.activeTask)}
            </p>
          )}
          {error && <p className="text-sm text-destructive mb-2">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={pending}>
            Cancel
          </Button>
          <Button type="button" variant="danger" onClick={handleRestart} disabled={pending}>
            <RotateCw className="h-3.5 w-3.5" /> {pending ? "Restarting…" : "Restart now"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
