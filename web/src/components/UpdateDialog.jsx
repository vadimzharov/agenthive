import React, { useState, useEffect } from "react";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { Checkbox } from "./ui/checkbox";
import { Button } from "./ui/button";
import { AlertTriangle } from "lucide-react";
import { api } from "../lib/api";
import { runningWork } from "../lib/taskHelpers.js";
import { describeUpdate } from "../lib/utils";
import { lineDiff } from "../lib/lineDiff";
import { OpencodeUpgradeWarning } from "./OpencodeUpgradeWarning.jsx";

// Shared single-agent update confirmation dialog used by both AgentPage
// and AgentsPage (InstanceTable). Contains the full warning text about
// pod restart behavior and buildkitd/registry immediate restart.
// Also shows skill diffs when the instance has outdated custom skills.
export function UpdateDialog({ open, onOpenChange, instance, onUpdated, onBackUp }) {
  const [pending, setPending] = useState(false);
  const [restart, setRestart] = useState(false);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState(false);
  const [skillDiffs, setSkillDiffs] = useState([]);
  const [skillsLoading, setSkillsLoading] = useState(false);

  // AgentPage renders this for every agent; an up-to-date agent has no
  // updateAvailable and no outdated skills, so there's nothing to confirm.
  const ua = instance?.updateAvailable;
  const outdated = instance?.skillsOutdated;

  // Fetch skill diffs when dialog opens and instance has outdated skills.
  // Guard inside the effect to avoid fetching for agents with no outdated skills.
  useEffect(() => {
    setSkillDiffs([]); // never show the previous agent's diff
    if (!open || !outdated?.length) return;
    setSkillsLoading(true);
    api.getSkillsOutdated(instance.spec.id)
      .then(setSkillDiffs)
      .catch(() => setSkillDiffs([]))
      .finally(() => setSkillsLoading(false));
  }, [open, instance?.spec?.id]);

  if (!instance || (!ua && !outdated?.length)) return null;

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
          <OpencodeUpgradeWarning change={instance.agentImageChange} onBackUp={onBackUp} />
          {ua && (
            <>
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
            </>
          )}
          {restart && instance?.activeTask?.status === "Running" && (
            <p className="text-xs text-amber-400 mb-2">
              Restarting cancels {runningWork(instance.activeTask)}.
              {instance.activeTask.queuedCount > 0 && ` ${instance.activeTask.queuedCount} queued task${instance.activeTask.queuedCount > 1 ? "s" : ""} stay${instance.activeTask.queuedCount === 1 ? "s" : ""} queued and run after the restart.`}
            </p>
          )}
          {outdated?.length > 0 && (
            <div className="mt-3">
              <p className="text-sm font-medium mb-1 text-[#c084fc]">
                {outdated.length} custom skill{outdated.length > 1 ? "s" : ""} have been updated:
              </p>
              {skillsLoading ? (
                <p className="text-xs text-muted-foreground">Loading diffs…</p>
              ) : (
                skillDiffs.map((entry) => (
                  <details
                    key={entry.name}
                    className="mb-2"
                    open={outdated.length === 1}
                  >
                    <summary className="text-xs font-medium text-muted-foreground cursor-pointer hover:text-foreground">
                      {entry.name}
                    </summary>
                    {entry.appliedContent === null && (
                      <p className="text-xs text-amber-300 mt-1">
                        Applied copy not found; showing the library version.
                      </p>
                    )}
                    <div className="overflow-auto rounded border border-border max-h-48 mt-1">
                      <table className="w-full text-[11px] font-mono">
                        <tbody>
                          {lineDiff(entry.appliedContent, entry.libraryContent).map((d, li) => (
                            <tr
                              key={li}
                              className={
                                d.type === "remove" ? "bg-red-950/40 text-red-300" :
                                d.type === "add" ? "bg-emerald-950/40 text-emerald-300" :
                                "text-muted-foreground"
                              }
                            >
                              <td className="select-none w-4 pr-1 text-right px-1">
                                {d.type === "add" ? "+" : d.type === "remove" ? "−" : " "}
                              </td>
                              <td className="whitespace-pre-wrap break-all pr-2">{d.line || " "}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  </details>
                ))
              )}
              <p className="text-xs text-muted-foreground mt-1">
                The running agent picks up the new version automatically, usually within a minute.
              </p>
            </div>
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
