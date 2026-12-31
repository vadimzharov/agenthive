import React, { useEffect, useState } from "react";
import { useTicker } from "../lib/useTicker";
import { AlertTriangle, Check, CircleDashed, Loader2, X, Minus, Pencil, Trash2, RefreshCw, Lock } from "lucide-react";
import { keepHomeFolderResolvedPath } from "./instance-dialog/keepHomeFolders.js";
import { PhaseBadge } from "./ui/badge";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { api } from "../lib/api";
import { instanceConditions } from "../lib/instanceActions.js";
import { cn, formatRelativeTime } from "../lib/utils";
import { taskPodCompactLine } from "../lib/taskTimes.js";
import { createFailureBanner, createFailureDetail, hintFor, retryFailureText } from "./statusErrors";
import { BackupProgressCard } from "./BackupProgressCard";

// Negative-polarity conditions: True means something is wrong.
const NEGATIVE_CONDITIONS = new Set(["HostConflict"]);

// Returns true when the condition status is "good" (not a problem).
// For negative-polarity conditions (HostConflict), True is bad.
// For all others (standard Kubernetes conditions), True is good.
function conditionIsGood(c) {
	if (NEGATIVE_CONDITIONS.has(c.type)) return c.status !== "True";
	return c.status === "True";
}

// Progress of an instance's latest apply and its conditions, as the
// AgentInstance controller records them (issue #141, the progress half of
// #42): `steps` and `conditions` on the instance. Plus, on the Status tab,
// the live pods, containers, volumes and events behind it (#42).

const STEP_ICON = {
  Pending: <CircleDashed className="h-3.5 w-3.5 text-muted-foreground" />,
  Running: <Loader2 className="h-3.5 w-3.5 animate-spin text-sky-400" />,
  Done: <Check className="h-3.5 w-3.5 text-emerald-400" />,
  Failed: <X className="h-3.5 w-3.5 text-red-400" />,
  Skipped: <Minus className="h-3.5 w-3.5 text-muted-foreground/60" />,
};

const ITEM_ICON = {
  Pending: <CircleDashed className="h-3 w-3 text-muted-foreground" />,
  Running: <Loader2 className="h-3 w-3 animate-spin text-sky-400" />,
  Done: <Check className="h-3 w-3 text-emerald-400" />,
  Failed: <X className="h-3 w-3 text-red-400" />,
  Skipped: <Minus className="h-3 w-3 text-muted-foreground/60" />,
};

function duration(step) {
  if (!step.startedAt || !step.finishedAt) return "";
  const ms = new Date(step.finishedAt) - new Date(step.startedAt);
  return ms < 1000 ? "<1s" : `${Math.round(ms / 1000)}s`;
}

// "1:05" from milliseconds.
export function formatElapsed(ms) {
  const s = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const ss = String(s % 60).padStart(2, "0");
  return h ? `${h}:${String(m).padStart(2, "0")}:${ss}` : `${m}:${ss}`;
}

function firstLine(s) {
  return (s || "").split("\n").map((l) => l.trim()).find(Boolean) || "";
}

// The step that's running or failed, where it is among the steps that
// apply, and when the apply started. Null when nothing is going on.
export function stepProgress(inst) {
  const steps = (inst?.steps || []).filter((s) => s.state !== "Skipped");
  const idx = steps.findIndex((s) => s.state === "Running" || s.state === "Failed");
  if (idx < 0) return null;
  const startedAt = steps.map((s) => s.startedAt).filter(Boolean).sort()[0];
  const done = steps.filter((s) => s.state === "Done").length;
  return { step: steps[idx], index: idx + 1, total: steps.length, done, startedAt };
}

// "Helm release (4/7)": the step in progress (or the one that failed), and
// where it is among the steps that apply. Empty when nothing is going on.
export function stepSummary(inst) {
  const p = stepProgress(inst);
  if (!p) return "";
  return `${p.step.state === "Failed" ? "Failed at" : "Step"}: ${p.step.name} (${p.index}/${p.total})`;
}

export function hasRunningStep(inst) {
  return (inst?.steps || []).some((s) => s.state === "Running");
}

// One line saying why an instance isn't fine, or what it's doing (issue
// #42): shown under the phase pill in the Agents table and in the Hive
// tooltip. { text, tone } or null when there's nothing to add.
export function statusReason(inst) {
  if (!inst) return null;
  const p = stepProgress(inst);
  if (p?.step.state === "Failed") {
    const item = (p.step.items || []).find((i) => i.state === "Failed");
    if (item) return { text: `clone ${item.name}: ${firstLine(item.error)}`, tone: "error" };
    return { text: `${p.step.name}: ${firstLine(p.step.error)}`, tone: "error" };
  }
  switch (inst.phase) {
    case "Provisioning":
    case "Updating":
      if (p) {
        // The workload's own step: say what the pod is waiting on.
        const extra = inst.message && !/^(being created|applying the latest change)$/.test(inst.message) ? `: ${inst.message}` : "";
        return { text: `${p.step.name}${extra}`, tone: "progress" };
      }
      return inst.message ? { text: inst.message, tone: "progress" } : null;
    case "Degraded":
      return inst.message ? { text: inst.message, tone: "warn" } : null;
    case "Deleting":
      // The record stays until its namespaces are gone (#293); the message
      // says which namespace it's waiting for and, when Kubernetes reports
      // one, what's holding it (a finalizer, leftover content).
      if (!inst.message) return null;
      return { text: inst.message, tone: /remaining|fail/i.test(inst.message) ? "warn" : "progress" };
    case "Failed":
    case "Unknown":
      return inst.message ? { text: inst.message, tone: "error" } : null;
    case "Running":
      // A running task whose pod is stuck, say.
      return inst.message ? { text: inst.message, tone: "warn" } : null;
    case "Stopping":
    case "Starting":
    case "BackingUp":
    case "Restoring":
      return inst.message ? { text: inst.message, tone: "progress" } : null;
    case "NotDeployed":
      return inst.message ? { text: inst.message, tone: "warn" } : null;
    case "Stopped":
      return null;
    default:
      return null;
  }
}

export const REASON_TONE = {
  error: "text-red-300/90",
  warn: "text-amber-300/90",
  progress: "text-sky-300/90",
};

export { hintFor };

export function StepList({ steps, compact = false, taskPod = null }) {
  useTicker(Boolean(taskPod), 60_000);
  const startup = taskPodCompactLine(taskPod);
  if (!steps?.length) return null;
  return (
    <ol className={cn("space-y-1", compact ? "text-xs" : "text-sm")}>
      {steps.map((s) => (
        <li key={s.name} className={cn("flex items-start gap-2", s.state === "Skipped" && "text-muted-foreground/60")}>
          <span className="mt-0.5 shrink-0">{STEP_ICON[s.state] || STEP_ICON.Pending}</span>
          <span className="min-w-0 flex-1">
            {s.name}
            {s.state === "Skipped" && <span className="ml-1.5 text-xs">(not needed)</span>}
            {s.name === "Pod starting" && startup?.warning && (
              <span className="mt-1 block text-xs font-medium text-amber-300">Slow init: {startup.warning}</span>
            )}
            {s.items?.length > 0 && <StepItems items={s.items} compact={compact} />}
            {s.error && (
              s.items?.some((i) => i.state === "Failed") ? (
                <details className="mt-1 text-xs text-muted-foreground">
                  <summary className="cursor-pointer select-none">Raw error</summary>
                  <span className="block break-words font-mono text-[11px]">{s.error}</span>
                </details>
              ) : (
                <span className="block text-xs text-destructive break-words">{s.error}</span>
              )
            )}
          </span>
          {!compact && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">{duration(s)}</span>}
        </li>
      ))}
    </ol>
  );
}

function StepItems({ items, compact }) {
  return (
    <ul className="mt-1 mb-1 space-y-1 text-xs">
      {items.map((it, i) => (
        <li key={i} className={cn("flex items-start gap-2", it.state === "Pending" && "text-muted-foreground")}>
          <span className="mt-0.5 shrink-0">{ITEM_ICON[it.state] || ITEM_ICON.Pending}</span>
          <div className="min-w-0">
            <span className="break-all font-mono">{it.name}</span>
            {it.state === "Pending" && <span className="ml-1.5">{it.error ? "(waiting)" : "(not reached)"}</span>}
            {it.state === "Skipped" && <span className="ml-1.5 text-muted-foreground">(already cloned)</span>}
            {it.error && !compact && (
              <>
                <pre className="mt-1 whitespace-pre-wrap break-words rounded bg-black/40 px-2.5 py-1.5 font-mono text-[11px] text-red-100/80">{it.error}</pre>
                {hintFor(it.error) && <div className="mt-1 text-muted-foreground">Hint: {hintFor(it.error)}</div>}
              </>
            )}
            {it.error && compact && <span className="block text-destructive break-words">{firstLine(it.error)}</span>}
          </div>
        </li>
      ))}
    </ul>
  );
}

const DETAILS_INTERVAL = 4000;

// Polls the instance's live details while the Status tab is open.
function useInstanceDetails(name) {
  const [details, setDetails] = useState(null);
  const [error, setError] = useState("");
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let cancelled = false;
    let timer;
    const load = async () => {
      try {
        const d = await api.getInstanceDetails(name);
        if (!cancelled) {
          setDetails(d);
          setError("");
        }
      } catch (err) {
        if (!cancelled) setError(err.message);
      }
      if (!cancelled && document.visibilityState !== "hidden") timer = setTimeout(load, DETAILS_INTERVAL);
    };
    load();
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [name, tick]);
  return { details, error, refresh: () => setTick((t) => t + 1) };
}

function SectionTitle({ children, right }) {
  return (
    <div className="mb-2 flex items-center justify-between gap-3">
      <h3 className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">{children}</h3>
      {right}
    </div>
  );
}

// Full status view: the agent page's Status tab.
export function InstanceStatusPanel({ instance, onEdit, editDisabledReason, onDelete, onProtectionChange, onStopOrStart, onResetBuildCache, showBackupProgress, children }) {
  const [protectionBusy, setProtectionBusy] = useState(false);
  const [protectionError, setProtectionError] = useState("");
  const conditions = instance.conditions || [];
  const { details, error: detailsError, refresh } = useInstanceDetails(instance.spec.id);
  const progress = stepProgress(instance);
  const running = progress?.step.state === "Running" && ["Provisioning", "Updating"].includes(instance.phase);
  useTicker(running);

  const workloadPod = details?.pods?.find((p) => p.workload);
  // A create that failed: either its failed attempt (steps say where), or
  // the next attempt running while the last one's error stands.
  const createFailed = instance.phase === "Failed" && progress?.step.state === "Failed";
  const createRetrying = instance.phase === "Failed" && instance.spec.provisioning && !createFailed;
  const createDetail = createFailureDetail(progress?.step);
  const bannerError = createDetail || instance.applyError || "";
  const bannerHint = hintFor(bannerError);
  const banner = createFailed || createRetrying ? null : diagnosis(instance, workloadPod);
  const stepsTitle = instance.phase === "Provisioning" || createFailed || createRetrying ? "Creating" : "Latest change";

  return (
    <div className="h-full overflow-y-auto">
      <div className="max-w-4xl mx-auto px-8 py-6 space-y-6">
        {children}
        {showBackupProgress && <BackupProgressCard instance={instance} />}
        {!instanceConditions(instance).restoreOnHold && <section className="rounded-lg border border-border p-4">
          <label className="flex items-start justify-between gap-4">
            <span><span className="flex items-center gap-2 text-sm font-medium">{instance.spec.deletionProtection && <Lock className="h-3.5 w-3.5" />}Deletion protection</span><span className="mt-1 block text-xs text-muted-foreground">Prevents this agent from being deleted until you turn this off.</span></span>
            <Checkbox aria-label="Deletion protection" className="mt-1" checked={instance.spec.deletionProtection === true} disabled={protectionBusy || !onProtectionChange} onCheckedChange={async (checked) => { setProtectionBusy(true); setProtectionError(""); try { await onProtectionChange(checked === true); } catch (err) { setProtectionError(err.message); } finally { setProtectionBusy(false); } }} />
          </label>
          {protectionError && <p className="mt-2 text-xs text-destructive">{protectionError}</p>}
        </section>}
        {onStopOrStart && (instance.phase === "NotDeployed" || instance.spec.mode !== "task") && !instanceConditions(instance).restoreOnHold && instance.phase !== "BackingUp" && (
          <section className="rounded-lg border border-border p-4">
            <div className="flex items-center gap-3">
              {["Stopping", "Starting"].includes(instance.phase) ? (
                <span className="inline-flex items-center gap-1.5 text-sm text-muted-foreground">
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  {instance.phase === "Stopping" ? "Shutting down…" : "Starting…"}
                </span>
              ) : instance.phase === "NotDeployed" ? (
                <Button size="sm" onClick={() => onStopOrStart("start", instance)}>Start</Button>
              ) : instance.spec.stopped ? (
                <>
                  <Button size="sm" onClick={() => onStopOrStart("start", instance)}>
                    Start
                  </Button>
                  <span className="text-xs text-muted-foreground">Restore workloads and resume the agent</span>
                </>
              ) : (
                <>
                  <Button size="sm" variant="secondary" onClick={() => onStopOrStart("stop", instance)}>
                    Stop
                  </Button>
                  <span className="text-xs text-muted-foreground">Scale workloads to zero and cancel active tasks</span>
                </>
              )}
            </div>
          </section>
        )}

        <section>
          <div className="flex flex-wrap items-center gap-3 status-status-line">
            <PhaseBadge phase={instanceConditions(instance).restoreOnHold ? "OnHold" : instance.phase} title={[instance.message, instanceConditions(instance).restoreOnHold?.message, stepSummary(instance)].filter(Boolean).join("\n")} />
            <span className="min-w-0 flex-1 text-sm text-muted-foreground break-words">
              {createFailed || createRetrying || banner ? "" : instance.message}
            </span>
            <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
              {details && <>updated {formatRelativeTime(details.fetchedAt)}</>}
              <button type="button" onClick={refresh} title="Refresh" className="rounded p-1 hover:bg-muted hover:text-foreground">
                <RefreshCw className="h-3.5 w-3.5" />
              </button>
            </span>
          </div>
          {instanceConditions(instance).settingsOutOfDate && <p className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-200">Settings may be out of date: {instanceConditions(instance).settingsOutOfDate.message || instanceConditions(instance).settingsOutOfDate.reason}</p>}
          {onResetBuildCache && instance.spec.capabilities?.buildkit != null && /buildkitd.*CrashLoopBackOff/i.test(instance.message || "") && (
            <div className="mt-3 flex flex-wrap items-center justify-between gap-3 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-200">
              <span>buildkitd is in CrashLoopBackOff. Resetting its disposable cache may help it start.</span>
              <Button size="sm" variant="secondary" onClick={onResetBuildCache}>Reset build cache…</Button>
            </div>
          )}
          {instance.applyError && instance.phase !== "Failed" && (
            <p className="mt-3 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive break-words">
              The last change failed to apply (AgentHive keeps retrying; edit the instance to fix it): {instance.applyError}
            </p>
          )}
        </section>

        {(createFailed || createRetrying) && (
          <div className="rounded-md border border-destructive/30 bg-destructive/10 px-4 py-3">
            <div className="flex flex-wrap items-start justify-between gap-4">
              <div className="min-w-0 flex-1 text-sm">
                {createFailed ? (
                  <>
                    <div className="font-medium text-red-200">{createFailureBanner(progress.step)}</div>
                    {bannerHint && <div className="mt-1 text-xs text-red-100/70">Hint: {bannerHint}</div>}
                    <div className="mt-0.5 text-xs text-red-100/70">
                      AgentHive keeps retrying, but most failures won't fix themselves. Edit the agent to fix it, or delete it.
                    </div>
                  </>
                ) : (
                  <>
                    <div className="font-medium text-red-200">Creating failed. AgentHive is retrying it now</div>
                    <div className="mt-0.5 text-xs text-red-100/70 break-words">{retryFailureText(instance.applyError)}</div>
                    {bannerHint && <div className="mt-1 text-xs text-red-100/70">Hint: {bannerHint}</div>}
                  </>
                )}
              </div>
              <div className="flex shrink-0 gap-2">
                {(onEdit || editDisabledReason) && (
                  <Button size="sm" disabled={!onEdit} title={!onEdit ? editDisabledReason : undefined} onClick={() => onEdit?.(instance)}>
                    <Pencil className="h-3.5 w-3.5" /> Edit &amp; retry
                  </Button>
                )}
                {onDelete && (
                  <span title={instance.spec.deletionProtection ? "Turn off deletion protection before deleting this agent" : undefined}>
                    <Button size="sm" variant="danger" disabled={instance.spec.deletionProtection === true} onClick={() => onDelete(instance)}>
                      <Trash2 className="h-3.5 w-3.5" /> Delete
                    </Button>
                  </span>
                )}
              </div>
            </div>
          </div>
        )}

        {banner && !createFailed && <DiagnosisBanner {...banner} />}

        <section>
          <SectionTitle
            right={
              progress?.startedAt && (running || createFailed) ? (
                <span className="text-xs text-muted-foreground tabular-nums">
                  started {new Date(progress.startedAt).toLocaleTimeString()}
                  {running && <> · {formatElapsed(Date.now() - new Date(progress.startedAt))} elapsed</>}
                </span>
              ) : null
            }
          >
            {stepsTitle}
          </SectionTitle>
          {instance.steps?.length ? (
            <StepList steps={instance.steps} taskPod={instance.taskPod} />
          ) : (
            <p className="text-sm text-muted-foreground">No change applied since AgentHive started tracking steps.</p>
          )}
        </section>

        {instanceConditions(instance).restoreOnHold && <p className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-200">On hold: {instanceConditions(instance).restoreOnHold.message || instanceConditions(instance).restoreOnHold.reason}</p>}
        {conditions.length > 0 && (
          <section>
            <SectionTitle>Conditions</SectionTitle>
            <table className="w-full text-sm">
              <tbody>
                {conditions.map((c) => (
                  <tr key={c.type} className="border-t border-border align-top">
                    <td className="py-1.5 pr-4 font-medium">{c.type}</td>
                    <td className={cn("py-1.5 pr-4", conditionIsGood(c) ? "text-emerald-400" : "text-amber-300")}>{c.status}</td>
                    <td className="py-1.5 pr-4 text-muted-foreground">{c.reason}</td>
                    <td className="py-1.5 text-muted-foreground break-words">{c.message}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </section>
        )}

        {instance.spec.mode !== "task" && instance.lastRestart && (
          <section>
            <SectionTitle>Last unplanned restart</SectionTitle>
            <div className={cn("rounded-md border px-3 py-2 text-sm",
              instance.lastRestart.at && Date.now() - new Date(instance.lastRestart.at) < 3600_000
                ? "border-amber-500/30 bg-amber-500/10 text-amber-200"
                : "border-border text-foreground"
            )}>
              <span className="font-medium">{instance.lastRestart.message}</span>
              <span className="ml-2 text-muted-foreground">· {formatRelativeTime(instance.lastRestart.at)}</span>
              {instance.lastRestart.at && (
                <span className="ml-1 text-xs text-muted-foreground" title={new Date(instance.lastRestart.at).toLocaleString()}>(full time on hover)</span>
              )}
              {instance.lastRestart.reason === "evicted" && /home/i.test(instance.lastRestart.message || "") && (
                <div className="mt-1 text-xs text-muted-foreground">
                  Hint: raise <strong>Home folder size</strong> or keep files in <code className="rounded bg-muted px-1">/workspace</code>.
                </div>
              )}
            </div>
          </section>
        )}

        {instance.spec.mode !== "task" && (
          <section>
            <SectionTitle>What a restart keeps</SectionTitle>
            <div className="rounded-md border border-border p-3 text-sm">
              <div className="flex flex-col gap-2">
                <div className="flex gap-3">
                  <span className="w-16 shrink-0 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Kept</span>
                  <span className="text-muted-foreground">
                    <code className="rounded bg-muted px-1 text-[12px]">/workspace</code>
                    {instance.definition?.paths?.config && <>, <code className="rounded bg-muted px-1 text-[12px]">{instance.definition.paths.config}</code></>}
                    {instance.definition?.paths?.data && <>, <code className="rounded bg-muted px-1 text-[12px]">{instance.definition.paths.data}</code></>}
                    {instance.definition?.paths?.uploads && <>, <code className="rounded bg-muted px-1 text-[12px]">{instance.definition.paths.uploads}</code></>}
                    {instance.spec.keepHomeFolders && instance.spec.keepHomeFolders.length > 0 && <>
                      {instance.spec.keepHomeFolders.map((f) => <>, <code className="rounded bg-muted px-1 text-[12px]">{keepHomeFolderResolvedPath(f, instance.definition?.user?.home)}</code></>)}
                    </>}
                  </span>
                </div>
                <div className="flex gap-3">
                  <span className="w-16 shrink-0 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Deleted</span>
                  <span className="text-muted-foreground">Everything else in the home folder, <code className="rounded bg-muted px-1 text-[12px]">/tmp</code>, and running processes</span>
                </div>
              </div>
            </div>
          </section>
        )}

        {instance.hostConflicts && instance.hostConflicts.length > 0 && (
          <section>
            <SectionTitle>Hostname conflicts</SectionTitle>
            <div className="rounded-md border border-amber-500/30 bg-amber-500/10 px-4 py-3">
              <div className="flex items-start gap-2.5">
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-300" />
                <div className="min-w-0 flex-1 text-sm space-y-2">
                  <div className="font-medium text-amber-200">
                    One or more hostnames conflict with other resources on the cluster
                  </div>
                  {instance.hostConflicts.map((c, i) => (
                    <div key={i} className="text-xs text-amber-100/80 break-words">
                      {c.conflictsWith.kind === "SameInstance" ? (
                        <><span className="font-medium">{c.field}</span> ({c.host}) is duplicated (also <span className="font-medium">{c.conflictsWith.name}</span>)</>
                      ) : (
                        <><span className="font-medium">{c.field}</span> ({c.host}) conflicts with{" "}
                          {c.conflictsWith.instance ? (
                            <span>instance <span className="font-medium">{c.conflictsWith.instance}</span> ({c.conflictsWith.kind}/{c.conflictsWith.name})</span>
                          ) : (
                            <span>{c.conflictsWith.kind}/{c.conflictsWith.name} in {c.conflictsWith.namespace}</span>
                          )}
                        </>
                      )}
                    </div>
                  ))}
                </div>
              </div>
            </div>
          </section>
        )}

        {detailsError && <p className="text-sm text-destructive">Couldn't load the live details: {detailsError}</p>}
        {details?.errors?.map((e) => (
          <p key={e} className="text-xs text-amber-300">{e}</p>
        ))}
        {details && <LiveDetails details={details} />}
      </div>
    </div>
  );
}

// The banner above the steps for a Degraded instance: the one-line reason,
// a hint, and the crashing container's last log lines.
function diagnosis(instance, pod) {
  if (!["Degraded", "Failed", "Unknown"].includes(instance.phase) && !(instance.phase === "Running" && instance.message)) return null;
  if (!instance.message) return null;
  const tone = instance.phase === "Degraded" || instance.phase === "Running" ? "warn" : "error";
  const bad = pod?.containers?.find((c) => c.logTail);
  return { title: instance.message, hint: hintFor(instance.message), log: bad?.logTail, logOf: bad, tone };
}

function DiagnosisBanner({ title, hint, log, logOf, tone }) {
  const warn = tone === "warn";
  return (
    <div className={cn("rounded-md border px-4 py-3", warn ? "border-amber-500/30 bg-amber-500/10" : "border-destructive/30 bg-destructive/10")}>
      <div className="flex items-start gap-2.5">
        <AlertTriangle className={cn("mt-0.5 h-4 w-4 shrink-0", warn ? "text-amber-300" : "text-red-300")} />
        <div className="min-w-0 flex-1 text-sm">
          <div className={cn("font-medium break-words", warn ? "text-amber-200" : "text-red-200")}>{title}</div>
          {hint && <div className={cn("mt-0.5 text-xs", warn ? "text-amber-100/70" : "text-red-100/70")}>{hint}</div>}
          {log && (
            <>
              <pre className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap break-words rounded bg-black/40 px-2.5 py-1.5 font-mono text-[11px] leading-relaxed text-foreground/80">{log}</pre>
              <div className="mt-1 text-[11px] text-muted-foreground">
                Last lines of <span className="font-mono">{logOf.name}</span>'s log
                {logOf.state === "waiting" && logOf.restarts > 0 ? " (its previous run)" : ""}
              </div>
            </>
          )}
        </div>
      </div>
    </div>
  );
}

const STATE_TONE = { running: "text-emerald-300", waiting: "text-amber-300", terminated: "text-muted-foreground" };

function containerTone(c) {
  if (c.state === "terminated") return c.exitCode === 0 ? "text-emerald-300" : "text-red-300";
  if (c.state === "waiting" && c.reason && !["ContainerCreating", "PodInitializing"].includes(c.reason)) return "text-amber-300";
  return STATE_TONE[c.state] || "";
}

function LiveDetails({ details }) {
  const [warningsOnly, setWarningsOnly] = useState(false);
  const events = warningsOnly ? details.events.filter((e) => e.type === "Warning") : details.events;
  return (
    <>
      <section>
        <SectionTitle>Pods</SectionTitle>
        {details.pods.length === 0 ? (
          <p className="text-sm text-muted-foreground">No pods in this agent's namespace yet.</p>
        ) : (
          <div className="space-y-4">
            {details.pods.map((p) => (
              <PodCard key={p.name} pod={p} />
            ))}
          </div>
        )}
      </section>

      <section>
        <SectionTitle>Volumes</SectionTitle>
        {details.volumes.length === 0 ? (
          <p className="text-sm text-muted-foreground">No volumes.</p>
        ) : (
          <div className="flex flex-wrap gap-2 text-xs">
            {details.volumes.map((v) => (
              <span key={v.namespace + "/" + v.name} className="rounded-md border border-border bg-card px-2.5 py-1.5" title={v.storageClass ? `StorageClass ${v.storageClass}` : undefined}>
                <span className="font-mono">{v.name}</span>{" "}
                {v.namespace !== details.pods[0]?.namespace && <span className="text-muted-foreground">{v.namespace} </span>}
                <span className={v.phase === "Bound" ? "text-emerald-300" : "text-amber-300"}>{v.phase}</span>{" "}
                <span className="text-muted-foreground">{v.size}</span>
              </span>
            ))}
          </div>
        )}
      </section>

      <section>
        <SectionTitle
          right={
            <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <input type="checkbox" className="accent-amber-400" checked={warningsOnly} onChange={(e) => setWarningsOnly(e.target.checked)} />
              Warnings only
            </label>
          }
        >
          Recent events
        </SectionTitle>
        {events.length === 0 ? (
          <p className="text-sm text-muted-foreground">No {warningsOnly ? "warning " : ""}events. Kubernetes keeps events for about an hour.</p>
        ) : (
          <div className="overflow-x-auto rounded-md border border-border">
            <table className="w-full text-xs">
              <tbody>
                {events.map((e, i) => (
                  <tr key={i} className="border-b border-border align-top last:border-0">
                    <td className="whitespace-nowrap px-3 py-1.5 font-mono text-muted-foreground" title={e.time ? new Date(e.time).toLocaleString() : ""}>
                      {e.time ? new Date(e.time).toLocaleTimeString() : "—"}
                    </td>
                    <td className={cn("px-3 py-1.5 font-mono", e.type === "Warning" ? "text-amber-300" : "text-muted-foreground")}>{e.type}</td>
                    <td className="whitespace-nowrap px-3 py-1.5 font-mono">
                      {e.reason}
                      {e.count > 1 && <span className="text-muted-foreground"> ×{e.count}</span>}
                    </td>
                    <td className="max-w-[14rem] truncate whitespace-nowrap px-3 py-1.5 font-mono text-muted-foreground" title={e.object}>{e.object}</td>
                    <td className="whitespace-nowrap px-3 py-1.5 font-mono text-muted-foreground" title={e.namespace}>{e.namespace}</td>
                    <td className="px-3 py-1.5 break-words">{e.message}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <p className="mt-1.5 text-[11px] text-muted-foreground">
          The latest {details.events.length} events across this agent's namespaces (agent, build, capability, sandbox), newest first.
        </p>
      </section>
    </>
  );
}

function PodCard({ pod }) {
  // Determine workload label from pod labels or namespace.
  let workloadLabel = "";
  if (pod.namespace) {
    const nsParts = pod.namespace.split("-");
    if (nsParts.length > 2 && nsParts[0] === "hive") {
      const suffix = nsParts.slice(2).join("-");
      if (suffix === "build") {
        workloadLabel = "buildkitd";
      } else if (suffix === "sandbox") {
        workloadLabel = "sandbox";
      } else {
        workloadLabel = suffix;
      }
    }
  }
  return (
    <div className="overflow-hidden rounded-md border border-border">
      <div className="bg-card px-4 py-3 text-sm">
        <div className="flex flex-wrap gap-x-6 gap-y-1">
          <span className="font-mono">{pod.name}</span>
          {workloadLabel && <span className="text-xs rounded-full bg-muted px-1.5 py-0.5 text-muted-foreground">{workloadLabel} · {pod.namespace}</span>}
          {pod.namespace && !workloadLabel && <span className="text-xs text-muted-foreground">{pod.namespace}</span>}
          <span className="text-muted-foreground">phase <span className="text-foreground">{pod.phase}</span></span>
          {pod.node && <span className="text-muted-foreground">node <span className="text-foreground">{pod.node}</span></span>}
          {pod.startedAt && <span className="text-muted-foreground">started <span className="text-foreground">{formatRelativeTime(pod.startedAt)}</span></span>}
          <span className="text-muted-foreground">restarts <span className={pod.restarts > 0 ? "text-amber-300" : "text-foreground"}>{pod.restarts}</span></span>
        </div>
        {pod.conditions?.length > 0 && (
          <div className="mt-2 flex flex-wrap gap-2 text-xs">
            {pod.conditions.map((c) => (
              <span
                key={c.type}
                title={[c.reason, c.message].filter(Boolean).join(": ")}
                className={cn(
                  "inline-flex items-center gap-1 rounded-full px-2 py-0.5",
                  c.status === "True" ? "bg-emerald-950 text-emerald-300" : "bg-amber-950 text-amber-300"
                )}
              >
                {c.status === "True" ? <Check className="h-3 w-3" /> : <X className="h-3 w-3" />}
                {c.type}
              </span>
            ))}
          </div>
        )}
      </div>
      <div className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead className="bg-muted/50 text-xs uppercase tracking-wide text-muted-foreground">
            <tr>
              <th className="px-3 py-2 text-left font-semibold">Container</th>
              <th className="px-3 py-2 text-left font-semibold">State</th>
              <th className="px-3 py-2 text-left font-semibold">Reason</th>
              <th className="px-3 py-2 text-right font-semibold">Restarts</th>
              <th className="px-3 py-2 text-left font-semibold">Image</th>
            </tr>
          </thead>
          <tbody>
            {pod.containers.map((c) => (
              <tr key={(c.init ? "init-" : "") + c.name} className={cn("border-t border-border align-top", containerTone(c) === "text-amber-300" && "bg-amber-500/5", containerTone(c) === "text-red-300" && "bg-red-500/5")}>
                <td className="px-3 py-2 font-mono text-xs">
                  {c.name}
                  {c.init && <span className="ml-1 rounded bg-muted px-1 text-[10px] text-muted-foreground">init</span>}
                </td>
                <td className={cn("px-3 py-2", containerTone(c))}>
                  {c.state}
                  {c.state === "running" && !c.ready && <span className="text-xs text-amber-300"> (not ready)</span>}
                </td>
                <td className={cn("px-3 py-2", containerTone(c))} title={c.message || undefined}>
                  {c.reason || "—"}
                  {c.exitCode != null && c.exitCode !== 0 && <span className="text-xs text-muted-foreground"> (exit {c.exitCode})</span>}
                  {c.lastReason && c.state !== "terminated" && (
                    <span className="block text-xs text-muted-foreground">
                      last: {c.lastReason}
                      {c.lastExitCode != null && ` (exit ${c.lastExitCode})`}
                    </span>
                  )}
                  {c.message && c.state === "waiting" && c.reason !== "CrashLoopBackOff" && <span className="block max-w-md text-xs text-muted-foreground break-words">{c.message}</span>}
                </td>
                <td className={cn("px-3 py-2 text-right tabular-nums", c.restarts > 0 && "text-amber-300")}>{c.restarts}</td>
                <td className="max-w-[16rem] truncate px-3 py-2 font-mono text-xs text-muted-foreground" title={c.image}>{c.image}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {pod.containers.filter((c) => c.logTail && !pod.workload).map((c) => (
        <div key={c.name} className="border-t border-border px-4 py-2">
          <div className="text-[11px] text-muted-foreground">Last lines of <span className="font-mono">{c.name}</span>'s log</div>
          <pre className="mt-1 max-h-40 overflow-auto whitespace-pre-wrap break-words rounded bg-black/40 px-2.5 py-1.5 font-mono text-[11px] text-foreground/80">{c.logTail}</pre>
        </div>
      ))}
    </div>
  );
}
