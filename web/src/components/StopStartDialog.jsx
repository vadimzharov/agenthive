import React, { useEffect, useState } from "react";
import { Loader2, Play, Power } from "lucide-react";
import { Button } from "./ui/button";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { api } from "../lib/api";
import { isMissingRestoredCredentialValueError } from "../lib/credentialNeeds";
import { OpencodeUpgradeWarning } from "./OpencodeUpgradeWarning";

export function StopStartDialog({ open, onOpenChange, instance, action, onDone, onNavigate, onFillFromBackup, onBackUp }) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [preview, setPreview] = useState(null);
  const [loadingPreview, setLoadingPreview] = useState(false);

  useEffect(() => {
    if (open) {
      setError("");
      setPreview(null);
      setLoadingPreview(false);
    }
  }, [open]);

  const instanceId = instance?.spec.id;

  useEffect(() => {
    if (!open || !instanceId || action !== "stop") return;
    let cancelled = false;
    setLoadingPreview(true);
    api.getStopPreview(instanceId).then((data) => {
      if (!cancelled) setPreview(data);
    }).catch(() => {
      if (!cancelled) setPreview(null);
    }).finally(() => {
      if (!cancelled) setLoadingPreview(false);
    });
    return () => { cancelled = true; };
  }, [open, action, instanceId]);

  async function handleConfirm() {
    setPending(true);
    setError("");
    try {
      if (action === "stop") {
        await api.stopInstance(instance.spec.id);
      } else {
        await api.startInstance(instance.spec.id);
      }
      onOpenChange(false);
      onDone?.();
    } catch (err) {
      setError(err.message);
    } finally {
      setPending(false);
    }
  }

  if (!instance) return null;

  const isStop = action === "stop";
  const notDeployed = instance.phase === "NotDeployed";
  const taskRestart = notDeployed && instance.spec.mode === "task";
  const isTransition = ["Stopping", "Starting"].includes(instance.phase);
  const isNotDeployed = instance.phase === "NotDeployed" && action === "start" && instance.spec.mode !== "task";

  return (
    <Dialog open={open} onOpenChange={(v) => !pending && onOpenChange(v)}>
      <DialogContent>
        <DialogHeader title={isStop ? `Stop "${instance.spec.name}"?` : taskRestart ? `Start ${instance.spec.name}?` : `Start "${instance.spec.name}"?`} />
        <DialogBody>
          {isStop ? (
            <>
              <p className="text-sm mb-2">
                This will scale all workloads to zero and cancel any active tasks. The instance's data and configuration will be preserved.
              </p>
              {instance?.activeTask?.status === "Running" && instance.activeTask.queuedCount > 0 ? (
                <p className="text-sm text-amber-400 mb-2">
                  This cancels the running task &ldquo;{instance.activeTask.preview || "untitled"}&rdquo; and {instance.activeTask.queuedCount} queued task{instance.activeTask.queuedCount > 1 ? "s" : ""}.
                </p>
              ) : instance?.activeTask?.status === "Running" ? (
                <p className="text-sm text-amber-400 mb-2">
                  This cancels the running task &ldquo;{instance.activeTask.preview || "untitled"}&rdquo;.
                </p>
              ) : instance?.activeTask?.queuedCount > 0 ? (
                <p className="text-sm text-amber-400 mb-2">
                  This cancels {instance.activeTask.queuedCount} queued task{instance.activeTask.queuedCount > 1 ? "s" : ""}.
                </p>
              ) : null}
              {loadingPreview && (
                <div className="flex items-center gap-2 text-xs text-muted-foreground">
                  <Loader2 className="h-3.5 w-3.5 animate-spin" /> Checking sandbox workloads…
                </div>
              )}
              {!loadingPreview && preview && ((preview.scaled || []).length > 0 || (preview.leftRunning || []).length > 0) && (
                <div className="rounded-md border border-border p-3 text-xs space-y-2">
                  {(preview.scaled || []).length > 0 && (
                    <div>
                      <div className="font-medium mb-1">Workloads scaled to zero:</div>
                      <ul className="space-y-0.5 pl-4 text-muted-foreground">
                        {(preview.scaled || []).map((w, i) => (
                          <li key={i}>
                            <span className="font-mono">{w.name}</span> ({w.kind})
                            {w.replicas > 0 && ` — ${w.replicas} replica${w.replicas > 1 ? "s" : ""}`}
                          </li>
                        ))}
                      </ul>
                    </div>
                  )}
                  {(preview.leftRunning || []).length > 0 && (
                    <div>
                      <div className="font-medium mb-1">Workloads that keep running:</div>
                      <ul className="space-y-0.5 pl-4 text-muted-foreground">
                        {(preview.leftRunning || []).map((w, i) => (
                          <li key={i}>
                            <span className="font-mono">{w.name}</span> ({w.kind})
                            {w.source && ` — ${w.source}`}
                          </li>
                        ))}
                      </ul>
                    </div>
                  )}
                </div>
              )}
            </>
          ) : taskRestart ? (
            <div className="space-y-2 text-sm">
              <p>This agent was restored from a backup without its volumes.</p>
              <div className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-amber-200">
                <strong>Starting runs its task again</strong>, from the beginning, with a new, empty workspace. The output of the earlier run isn’t in the backup.
              </div>
              <p className="text-xs text-muted-foreground">Its repositories are cloned again, with new passwords and a new AgentHive key.</p>
            </div>
          ) : isNotDeployed && onFillFromBackup ? (
            <>
              <p className="text-sm mb-2">
                {instance.spec.name} was restored from an AgentHive backup. Its volumes weren't in that backup.
              </p>
              <div className="space-y-2">
                <button type="button" className="flex w-full items-start gap-3 rounded-md border border-border p-3 text-left text-sm hover:bg-muted/50" onClick={handleConfirm}>
                  <span className="mt-0.5 flex-none text-muted-foreground">●</span>
                  <div><span className="font-semibold">Start with empty volumes</span><p className="text-xs text-muted-foreground mt-0.5">The repositories are cloned again. Sign-ins, sessions and work in progress are gone.</p></div>
                </button>
                <button type="button" className="flex w-full items-start gap-3 rounded-md border border-border p-3 text-left text-sm hover:bg-muted/50" onClick={() => { onOpenChange(false); onFillFromBackup?.(); }}>
                  <span className="mt-0.5 flex-none text-muted-foreground">●</span>
                  <div><span className="font-semibold">Fill the volumes from a backup file</span><p className="text-xs text-muted-foreground mt-0.5">A file made with <b>Back up…</b> for this agent. Its settings are shown but not applied, unless you choose to.</p></div>
                </button>
              </div>
            </>
          ) : notDeployed ? (
            <p className="text-sm">Starts with empty volumes. Its repositories are cloned again, with new passwords and a new AgentHive key.</p>
          ) : (
            <p className="text-sm">
              This scales the agent and the workloads that Stop scaled down back up. Its workspace and config are as they were; tasks cancelled by the stop are not resumed.
            </p>
          )}
          {!isStop && instance?.agentImageChange?.warning?.code === "opencode-v1-to-v2" && (
            <div className="mt-3"><OpencodeUpgradeWarning change={instance.agentImageChange} onBackUp={onBackUp} /></div>
          )}
          {error && <p className="mt-2 text-sm text-destructive">{error}{!isStop && isMissingRestoredCredentialValueError(error) && <> <button type="button" className="underline" onClick={() => { onOpenChange(false); onNavigate?.({ type: "credentials" }); }}>Enter the value on the Credentials page</button>.</>}</p>}
        </DialogBody>
        <DialogFooter>
          <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={pending}>
            Cancel
          </Button>
          {!(isNotDeployed && onFillFromBackup) && (
            <Button
              type="button"
              variant={isStop ? "danger" : "default"}
              onClick={handleConfirm}
              disabled={pending || isTransition}
            >
              {pending ? "Working…" : isStop ? (
                <><Power className="h-3.5 w-3.5" /> Stop</>
              ) : taskRestart ? (
                <><Play className="h-3.5 w-3.5" /> Run the task again</>
              ) : (
                <><Play className="h-3.5 w-3.5" /> Start</>
              )}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
