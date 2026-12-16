import React, { useEffect, useState } from "react";
import { RotateCw } from "lucide-react";
import { Button } from "./ui/button";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { api } from "../lib/api";
import { restartTaskWarning } from "../lib/taskHelpers";

// Process restart dialog (#1018): restarts only the agent web process
// without replacing the pod. On 409 (old entrypoint, restart pending, etc.)
// falls back to opening the full RestartDialog with a reason.
const FALLBACK_REASONS = {
  "old-entrypoint": "This agent needs one full restart to get quick restarts.",
  "restart-pending": "A pending change requires a full pod restart first.",
  "not-running": "Process restart is only available while the agent is running.",
  "task-mode": "Process restart is not available for task-mode agents.",
  "not-web-agent": "Process restart is only available for web agents.",
  "not-provisioned": "Process restart is not available while the agent is being created.",
};

export function ProcessRestartDialog({ instance, onOpenChange, onRestarted, onFallbackRestart }) {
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
      await api.restartAgentProcess(instance.spec.id);
      onOpenChange(false);
      await onRestarted();
    } catch (err) {
      // 409 with processRestartUnavailable → fall back to pod restart
      if (err?.status === 409 && err?.code === "processRestartUnavailable") {
        onFallbackRestart(instance, FALLBACK_REASONS[err?.body?.reason] || "Process restart is not available; falling back to full pod restart.");
        return;
      }
      setError(err.message || String(err));
      setPending(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(v) => !pending && onOpenChange(v)}>
      <DialogContent>
        <DialogHeader title={instance ? `Restart "${instance.spec.name}" process?` : ""} />
        <DialogBody>
          <p className="text-sm mb-2">
            This restarts only the agent process. Your terminal tab and session will be preserved. The pod is not replaced.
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
            <RotateCw className="h-3.5 w-3.5" /> {pending ? "Restarting…" : "Restart agent"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
