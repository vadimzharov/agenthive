import React, { useEffect, useState } from "react";
import { Pencil, Trash2, ExternalLink, KeyRound, Check, Copy, Archive, PencilRuler, UserPen, ArrowDownCircle, Lock, Power, Play, Loader2, ListChecks, CornerDownRight, MoreVertical } from "lucide-react";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { Button } from "./ui/button";
import { PhaseBadge } from "./ui/badge";
import { stepSummary, stepProgress, statusReason, REASON_TONE, formatElapsed } from "./InstanceStatus";
import { useTicker } from "../lib/useTicker";
import { ModeIcon } from "./ui/mode-icon";
import { taskCompactLine } from "../lib/taskTimes";
import { RestartBadge, RestartDialog } from "./RestartDialog";
import { ProcessRestartDialog } from "./ProcessRestartDialog";
import { taskChipText } from "../lib/taskHelpers";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { Input } from "./ui/input";
import { Field } from "./ui/label";
import { api } from "../lib/api";
import { cachedDefinition } from "../lib/agentDefinitions.js";
import { cn, describeUpdate } from "../lib/utils";
import { effectiveOwner, ownerLabel } from "../lib/owner";
import { loadOwnerSuggestions } from "../lib/ownerSuggestions.js";
import { ConnectionsButton } from "./ConnectionsPanel";
import { dropdownMenuItems, primaryAction } from "../lib/rowActions.js";
import { instanceActions } from "../lib/instanceActions";
import { groupInstances } from "../lib/agenthiveAccess.js";
import { normalizeUserTags } from "./instance-dialog/tags.js";
import { TagChips } from "./TagChips";
import { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator } from "./ui/dropdown-menu";
import { formatCPUCell, formatMemory, memoryBarModel, sparklineCoordinates } from "./metrics/usage.js";
import { SaveAsTemplateDialog } from "./templates/SaveAsTemplateDialog.jsx";
import { InstanceDialog } from "./InstanceDialog.jsx";

export function InstanceTable({ instances, loading, error, onEdit, onDelete, onRestart, onOpenStatus, onOpenAgent, showOwners, onTransferOwner, onUpdate, onStopOrStart, canEdit, onRunTask, onOpenAgentTab, onTagsSaved, onTagClick, filtersActive, onClearFilters, metricsRows, user, onRestartAgent }) {
  const canEditFn = typeof canEdit === "function" ? canEdit : null;
  const groupedRows = groupInstances(instances);
  if (error) {
    return <p className="text-sm text-destructive px-4 py-6">Failed to load: {error}</p>;
  }
  if (loading) {
    return <p className="text-sm text-muted-foreground px-4 py-6">Loading…</p>;
  }
  if (instances.length === 0) {
    return (
      <p className="text-sm text-muted-foreground px-4 py-6">
        {filtersActive
          ? <>No agents match these filters. {onClearFilters && <button type="button" onClick={onClearFilters} className="text-foreground hover:underline">Clear filters</button>}.</>
          : "No instances yet."
        }
      </p>
    );
  }

  return (
    <Table>
      <Thead>
        <Tr>
          <Th>Name</Th>
          <Th>Agent</Th>
          <Th className="min-w-[16rem]">Phase</Th>
          <Th>Connections</Th>
          {metricsRows && <><Th className="whitespace-nowrap">CPU · last hour</Th><Th className="whitespace-nowrap">Memory · now / limit</Th></>}
          <Th></Th>
        </Tr>
      </Thead>
      <Tbody>
        {groupedRows.map(({ instance: original, child, parent, orphan }) => {
          const inst = { ...original, _lineage: { child, parent, orphan } };
          return (
          <InstanceRow
            key={inst.spec.id}
            inst={inst}
            user={user}
            onEdit={onEdit}
            onDelete={onDelete}
            onRestart={onRestart}
            onOpenStatus={onOpenStatus}
            onOpenAgent={onOpenAgent}
            showOwners={showOwners}
            onTransferOwner={onTransferOwner}
            onUpdate={onUpdate}
            onStopOrStart={canEditFn(inst) ? onStopOrStart : null}
            onRunTask={onRunTask}
            onOpenAgentTab={onOpenAgentTab}
            canEdit={canEditFn ? canEditFn(inst) : false}
            onTagsSaved={onTagsSaved}
            onTagClick={onTagClick}
            metrics={metricsRows?.[inst.spec.id]}
            showMetrics={Boolean(metricsRows)}
            onOpenMetrics={() => onOpenAgentTab?.(inst, "metrics")}
            onRestartAgent={onRestartAgent}
          />
          );
        })}
      </Tbody>
    </Table>
  );
}

function InstanceRow({ inst, onEdit, onDelete, onRestart, onOpenStatus, onOpenAgent, showOwners, onTransferOwner, onUpdate, onStopOrStart, onRunTask, onOpenAgentTab, canEdit, onTagsSaved, onTagClick, metrics, showMetrics, onOpenMetrics, user, onRestartAgent }) {
  const actions = instanceActions(inst);
  const menuItems = dropdownMenuItems(inst, canEdit, showOwners);
  const pAction = primaryAction(inst);

  const [saveConfigOpen, setSaveConfigOpen] = useState(false);
  const [saveConfigName, setSaveConfigName] = useState("");
  const [savingConfig, setSavingConfig] = useState(false);
  const [saveConfigError, setSaveConfigError] = useState("");
  const [transferOpen, setTransferOpen] = useState(false);
  const [transferOwner, setTransferOwner] = useState("");
  const [transferError, setTransferError] = useState("");
  const [ownerSuggestions, setOwnerSuggestions] = useState([]);
  const [transferring, setTransferring] = useState(false);
  const [tagEditorOpen, setTagEditorOpen] = useState(false);
  const [tagText, setTagText] = useState((inst.spec.tags || []).join(", "));
  const [tagError, setTagError] = useState("");
  const [savingTags, setSavingTags] = useState(false);
  const [saveAsTemplateOpen, setSaveAsTemplateOpen] = useState(false);
  const [createdTemplate, setCreatedTemplate] = useState(null);
  // Process restart from row menu (#1018)
  const [processRestartTarget, setProcessRestartTarget] = useState(null);
  const [restartFallbackTarget, setRestartFallbackTarget] = useState(null);
  const [restartFallbackReason, setRestartFallbackReason] = useState(null);

  useEffect(() => {
    if (!transferOpen) return;
    let active = true;
    loadOwnerSuggestions(api.listOwners).then((options) => {
      if (active) setOwnerSuggestions(options);
    });
    return () => { active = false; };
  }, [transferOpen]);

  async function saveTags(event) {
    event.preventDefault();
    const parsed = normalizeUserTags(tagText);
    if (parsed.error) {
      setTagError(parsed.error);
      return;
    }
    setSavingTags(true);
    setTagError("");
    try {
      await api.updateInstance(inst.spec.id, { tags: parsed.tags });
      setTagEditorOpen(false);
      await onTagsSaved?.();
    } catch (err) {
      setTagError(err.message);
    } finally {
      setSavingTags(false);
    }
  }

  function openSaveConfig() {
    setSaveConfigName(inst.spec.name);
    setSaveConfigError("");
    setSaveConfigOpen(true);
  }

  async function handleSaveConfig(ev) {
    ev.preventDefault();
    setSavingConfig(true);
    setSaveConfigError("");
    try {
      await api.saveInstanceConfig(inst.spec.id, saveConfigName);
      setSaveConfigOpen(false);
    } catch (err) {
      setSaveConfigError(err.message);
    } finally {
      setSavingConfig(false);
    }
  }

  async function handleTransfer(ev) {
    ev.preventDefault();
    setTransferError("");
    setTransferring(true);
    try {
      await onTransferOwner(inst.spec.id, transferOwner);
      setTransferOpen(false);
    } catch (err) {
      setTransferError(err.message);
    } finally {
      setTransferring(false);
    }
  }

  function handleMenuAction(action) {
    switch (action) {
      case "runTask": onRunTask?.(inst); break;
      // Let the dropdown finish closing before mounting a modal (#1044).
      case "saveConfig": window.setTimeout(openSaveConfig, 0); break;
      case "saveAsTemplate": window.setTimeout(() => setSaveAsTemplateOpen(true), 0); break;
      case "changeOwner": window.setTimeout(() => { setTransferOwner(effectiveOwner(inst.spec.owner)); setTransferError(""); setTransferOpen(true); }, 0); break;
      case "delete": onDelete?.(inst.spec.id); break;
      case "restartAgent":
        window.setTimeout(() => setProcessRestartTarget(inst), 0);
        break;
    }
  }

  const ownerDisplay = ownerLabel(inst.spec.owner);

  return (
    <Tr>
      <Td className="font-medium max-w-[16rem]">
        <div className="flex items-center gap-1.5">
          <ModeIcon instance={inst} />
          <div className="min-w-0">
          <button
            type="button"
            className="rounded-sm text-left text-foreground hover:text-accent hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50 overflow-hidden text-ellipsis whitespace-nowrap"
            title={`Open ${inst.spec.name}'s page`}
            aria-label={`Open ${inst.spec.name}'s page`}
            onClick={() => onOpenAgent?.(inst)}
          >
            {inst._lineage?.child && <CornerDownRight className="mr-1 inline h-3.5 w-3.5 text-muted-foreground shrink-0" aria-label="Child agent" />}
            <span className="inline-block max-w-[12rem] truncate" title={inst.spec.name}>{inst.spec.name}</span>
            {inst._lineage?.orphan && <span className="ml-2 text-[10px] text-muted-foreground">parent deleted</span>}
            {inst.spec.deletionProtection && <span className="ml-1 inline-block shrink-0" aria-label="Deletion protection enabled" title="Deletion protection is on"><Lock className="inline h-3 w-3 text-amber-400" /></span>}
          </button>
          {inst.spec.template && <div className="truncate pl-0 text-[11px] font-normal text-muted-foreground">from template {inst.spec.template}</div>}
          {inst._lineage?.child && <div className="truncate text-[10px] font-normal text-muted-foreground" title={`created by ${inst._lineage.parent.spec.name}`}>created by {inst._lineage.parent.spec.name}</div>}
          </div>
        </div>
        {showOwners && (
          <div className="whitespace-nowrap text-xs text-muted-foreground" title={effectiveOwner(inst.spec.owner)}>{effectiveOwner(inst.spec.owner) === "none:" ? ownerDisplay : `by ${ownerDisplay}`}</div>
        )}
        {inst.spec.tags?.length > 0 && (
          <div className="mt-1">
            <TagChips instance={inst} onTagClick={onTagClick} />
          </div>
        )}
        {tagEditorOpen && <form onSubmit={saveTags} className="mt-1 flex flex-wrap gap-1">
          <input aria-label={`Edit tags for ${inst.spec.name}`} value={tagText} onChange={(event) => setTagText(event.target.value)} className="min-w-0 flex-1 rounded border border-border bg-background px-1.5 py-1 text-xs" placeholder="team:payments, experimental" />
          <button type="submit" disabled={savingTags} className="rounded bg-primary px-2 py-1 text-xs text-primary-foreground">Save</button>
          {tagError && <span role="alert" className="w-full text-xs text-destructive">{tagError}</span>}
        </form>}
        {inst.spec.namespace && (
          <div className="whitespace-nowrap font-mono text-xs font-normal text-muted-foreground">{inst.spec.namespace}</div>
        )}
      </Td>
      <Td className="text-muted-foreground">{inst.spec.agentType || "opencode"}</Td>
      <Td>
        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            className="rounded-full hover:ring-1 hover:ring-border focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50"
            title={[inst.message, stepSummary(inst), "Open the Status tab"].filter(Boolean).join("\n")}
            onClick={() => onOpenStatus?.(inst)}
          >
            <PhaseBadge phase={inst.phase} />
          </button>
          <RestartBadge inst={inst} onRestart={onRestart} />
          <UpdateBadge updateAvailable={inst.updateAvailable} onUpdate={() => onUpdate?.(inst)} onRestart={onRestart} inst={inst} />
          {inst.skillsOutdated && inst.skillsOutdated.length > 0 && (
            <SkillsOutdatedBadge outdated={inst.skillsOutdated} onSkillsOutdated={() => onUpdate?.(inst)} />
          )}
          {inst.spec.mode !== "task" && inst.activeTask && (
            <TaskChip activeTask={inst.activeTask} onOpenAgentTab={() => onOpenAgentTab?.(inst, "tasks")} />
          )}
        </div>
        <PhaseDetail inst={inst} onOpenStatus={onOpenStatus} />
        {inst.spec.mode === "task" && <TaskTimeLine inst={inst} />}
      </Td>
      <Td>
        <ConnectionsButton inst={inst} />
      </Td>
      {showMetrics && <>
        <Td>
          {inst.phase === "Running" && metrics?.cpu?.length > 0 ? <button type="button" onClick={onOpenMetrics} className="flex items-center gap-1.5 rounded hover:bg-muted/40" title="Open CPU metrics">
            <CpuSparkline points={metrics.cpu} />
            <span className="whitespace-nowrap font-mono text-xs">{formatCPUCell(metrics.cpu[metrics.cpu.length - 1].cpuMillicores, metrics.cpuLimitMillicores)}</span>
          </button> : <span className="text-muted-foreground">—</span>}
        </Td>
        <Td>
          {inst.phase === "Running" && metrics?.cpu?.length > 0 && metrics?.at ? <button type="button" onClick={onOpenMetrics} className="flex items-center gap-1.5 rounded hover:bg-muted/40" title="Open memory metrics">
            <MemoryUsage memory={metrics.memory} />
          </button> : <span className="text-muted-foreground">—</span>}
        </Td>
      </>}
      <Td className="text-right">
        <div className="flex flex-wrap items-center justify-end gap-2">
          {/* Primary action */}
          {pAction === "stop" && onStopOrStart && (
            <Button variant="secondary" size="sm" onClick={() => onStopOrStart("stop", inst)}>
              <Power className="h-3.5 w-3.5" /> Stop
            </Button>
          )}
          {pAction === "start" && onStopOrStart && (
            <Button variant="secondary" size="sm" onClick={() => onStopOrStart("start", inst)}>
              <Play className="h-3.5 w-3.5" /> Start
            </Button>
          )}
          {pAction === "viewOutput" && (
            <Button variant="secondary" size="sm" onClick={() => onOpenAgent?.(inst)}>
              View output
            </Button>
          )}
          {/* Stopping / Starting transitions */}
          {!pAction && ["Stopping", "Starting"].includes(inst.phase) ? (
            <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              {inst.phase === "Stopping" ? "Stopping…" : "Starting…"}
            </span>
          ) : null}
          {/* Icon-only Edit — shown on every row; API enforces permissions */}
          <Button
            variant="ghost"
            size="icon"
            aria-label="Edit"
            title="Edit"
            onClick={() => onEdit(inst)}
          >
            <Pencil className="h-3.5 w-3.5" />
          </Button>
          {/* More menu */}
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon" aria-label="More actions" title="More actions">
                <MoreVertical className="h-4 w-4" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              {menuItems.map((item, idx) => {
                if (item.separator) {
                  return <DropdownMenuSeparator key={idx} />;
                }
                return (
                  <DropdownMenuItem
                    key={idx}
                    destructive={item.destructive}
                    disabled={item.disabled}
                    disabledReason={item.disabledReason}
                    onSelect={() => handleMenuAction(item.action)}
                  >
                    {item.label}
                  </DropdownMenuItem>
                );
              })}
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </Td>

      <Dialog open={saveConfigOpen} onOpenChange={setSaveConfigOpen}>
        <DialogContent>
          <DialogHeader title={`Save ${inst.spec.name}'s config`} />
          <form onSubmit={handleSaveConfig}>
            <DialogBody>
              <p className="text-xs text-muted-foreground mb-2">
                Saves this instance's current login + session history so a brand-new instance can restore it
                later, via the create-instance dialog. Doesn't affect this instance itself.
              </p>
              <Field label="Saved config name">
                <Input
                  required
                  pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?"
                  maxLength={63}
                  value={saveConfigName}
                  onChange={(e) => setSaveConfigName(e.target.value)}
                />
              </Field>
              {saveConfigError && <p className="text-sm text-destructive mb-2">{saveConfigError}</p>}
            </DialogBody>
            <DialogFooter>
              <Button type="button" variant="secondary" onClick={() => setSaveConfigOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" disabled={savingConfig}>
                {savingConfig ? "Saving…" : "Save"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      <SaveAsTemplateDialog open={saveAsTemplateOpen} onOpenChange={setSaveAsTemplateOpen} instanceId={inst.spec.id} user={user} onCreated={(template, openParameters) => openParameters && setCreatedTemplate(template)}/>
      {createdTemplate && <InstanceDialog open onOpenChange={(next) => !next && setCreatedTemplate(null)} user={user} instance={{ spec: createdTemplate.instance }} templateMode={{ template: createdTemplate, initialStep: "parameters", onSaved: async (payload) => { const updated = await api.updateTemplate(createdTemplate.id, payload); setCreatedTemplate(null); return updated; }}}/>}

      <Dialog open={transferOpen} onOpenChange={setTransferOpen}>
        <DialogContent>
          <DialogHeader title={`Change owner of ${inst.spec.name}`} />
          <form onSubmit={handleTransfer}>
            <DialogBody>
              <p className="text-xs text-muted-foreground mb-2">
                Transfer this instance to another user. Use the format <code>local:username</code>, <code>jwt:issuer#sub</code>, or <code>none:</code> for unowned.
              </p>
              <Field label="New owner">
                <Input
                  list={`owner-transfer-targets-${inst.spec.id}`}
                  required
                  value={transferOwner}
                  onChange={(e) => { setTransferOwner(e.target.value); setTransferError(""); }}
                  placeholder="local:bob"
                />
                <datalist id={`owner-transfer-targets-${inst.spec.id}`}>
                  {ownerSuggestions.map((option) => (
                    <option key={option.subject} value={option.subject}>{option.label}</option>
                  ))}
                </datalist>
              </Field>
              {transferError && <p className="text-sm text-destructive mb-2">{transferError}</p>}
            </DialogBody>
            <DialogFooter>
              <Button type="button" variant="secondary" onClick={() => setTransferOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" disabled={transferring}>
                {transferring ? "Transferring…" : "Transfer"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      <ProcessRestartDialog
        instance={processRestartTarget}
        onOpenChange={(v) => !v && setProcessRestartTarget(null)}
        onRestarted={() => { setProcessRestartTarget(null); onRestartAgent?.(inst); }}
        onFallbackRestart={(i, reason) => { setProcessRestartTarget(null); setRestartFallbackReason(reason); setRestartFallbackTarget(i); }}
      />
      <RestartDialog
        instance={restartFallbackTarget}
        onOpenChange={(v) => { !v && setRestartFallbackTarget(null); setRestartFallbackReason(null); }}
        onRestarted={() => { setRestartFallbackTarget(null); setRestartFallbackReason(null); onRestartAgent?.(inst); }}
        fallbackReason={restartFallbackReason}
      />
    </Tr>
  );
}

// Compact task timing line: "ran 14:02 → 14:37 (35m)" or "started 14:02 · 12m elapsed".
function TaskTimeLine({ inst }) {
  const startedAt = inst.taskStartedAt ? new Date(inst.taskStartedAt) : null;
  const completedAt = inst.taskCompletedAt ? new Date(inst.taskCompletedAt) : null;
  const isRunning = inst.taskStatus === "Running" || !inst.taskStatus;
  useTicker(isRunning && !!startedAt);
  const line = taskCompactLine(startedAt, completedAt, inst.phase);

  if (!line) return null;
  return <div className="mt-1 truncate text-xs text-muted-foreground tabular-nums whitespace-nowrap" title={line}>{line}</div>;
}

// Under the phase pill (issue #42): while a change is applied, a progress
// bar, the step count and the elapsed time; and the step, or why the
// instance is Degraded/Failed, in one line. Clicking it opens the Status
// tab.
function PhaseDetail({ inst, onOpenStatus }) {
  const progress = stepProgress(inst);
  // The bar is for a change being applied, not for a Degraded instance
  // whose pod-ready step is still open.
  const running = progress?.step.state === "Running" && ["Provisioning", "Updating"].includes(inst.phase);
  useTicker(running);
  const reason = statusReason(inst);
  if (!reason && !running) return null;
  return (
    <div className="mt-1.5">
      {running && (
        <div className="flex items-center gap-2">
          <div className="h-1 w-40 overflow-hidden rounded-full bg-muted">
            <div
              className="h-full rounded-full bg-sky-400 transition-[width] duration-500"
              style={{ width: `${Math.max(6, (progress.done / progress.total) * 100)}%` }}
            />
          </div>
          <span className="whitespace-nowrap text-xs tabular-nums text-muted-foreground">
            {progress.index}/{progress.total}
            {progress.startedAt && <> · {formatElapsed(Date.now() - new Date(progress.startedAt))}</>}
          </span>
        </div>
      )}
      {reason && (
        <button
          type="button"
          onClick={() => onOpenStatus?.(inst)}
          title={`${reason.text}\nOpen the Status tab`}
          className={cn("mt-1 block max-w-[22rem] truncate text-left text-xs hover:underline", REASON_TONE[reason.tone])}
        >
          {reason.text}
        </button>
      )}
    </div>
  );
}

// SkillsOutdatedBadge: shown when one or more attached custom skills have
// been updated in the library and the instance needs an update to apply them.
// Purple/violet to distinguish from the amber "Restart pending" badge.
// Clickable — fires onSkillsOutdated to open the skill diffs dialog.
export function SkillsOutdatedBadge({ outdated, onSkillsOutdated }) {
  return (
    <span
      className={
        "inline-flex items-center gap-1 whitespace-nowrap rounded-full bg-[#2e1065] text-[#c084fc] font-medium px-2.5 py-0.5 text-xs" +
        (onSkillsOutdated ? " cursor-pointer hover:bg-[#3b1278]" : "")
      }
      title={`Outdated skills: ${outdated.join(", ")}`}
      onClick={(e) => {
        if (onSkillsOutdated) {
          e.stopPropagation();
          onSkillsOutdated();
        }
      }}
      onKeyDown={(e) => {
        if (onSkillsOutdated && (e.key === "Enter" || e.key === " ")) {
          e.preventDefault();
          e.stopPropagation();
          onSkillsOutdated();
        }
      }}
      role={onSkillsOutdated ? "button" : undefined}
      tabIndex={onSkillsOutdated ? 0 : undefined}
    >
      <PencilRuler className="h-3 w-3" /> Skills outdated
    </span>
  );
}

// UpdateAvailableBadge: shown when the agent was rendered with an older
// chart or Harness settings and needs an explicit Update to apply them.
// Amber/orange to distinguish from both Restart pending and skills.
export function UpdateBadge({ updateAvailable, onUpdate, onRestart, inst, compact = false }) {
  if (!updateAvailable) return null;
  const desc = describeUpdate(updateAvailable);
  const tooltip = `Update available — ${desc ? desc + ": " : ""}${updateAvailable.reasons.join(", ")}`;
  const cls = compact
    ? "px-1.5 py-0.5 text-[9px]"
    : "px-2.5 py-0.5 text-xs";
  return (
    <span className="inline-flex items-center gap-1.5">
      <span
        className={cn(
          "inline-flex items-center gap-1 whitespace-nowrap rounded-full bg-amber-950 text-amber-300 font-medium cursor-pointer hover:bg-amber-900",
          cls
        )}
        title={tooltip}
        onClick={(e) => { e.stopPropagation(); onUpdate?.(); }}
        role="button"
        tabIndex={0}
      >
        <ArrowDownCircle className={compact ? "h-2.5 w-2.5" : "h-3 w-3"} /> {compact ? "Update" : "Update available"}
      </span>
      {inst?.restartPending && (
        <span
          className={cn(
            "inline-flex items-center gap-1 whitespace-nowrap rounded-full bg-amber-950 text-amber-300 font-medium cursor-pointer hover:bg-amber-900",
            cls
          )}
          title="Restart pending — click to restart"
          onClick={(e) => { e.stopPropagation(); onRestart?.(inst); }}
          role="button"
          tabIndex={0}
        >
          Restart
        </span>
      )}
    </span>
  );
}

// TaskChip: shows on persistent agent rows when there's an active task.
// "TASK 12m" for running, "TASK 2 queued" for queued tasks.
// Clicking opens the Tasks tab; the Run task button is in the row actions.
export function TaskChip({ activeTask, onOpenAgentTab }) {
  const text = taskChipText(activeTask);
  if (!text) return null;
  const isRunning = activeTask.status === "Running";
  const colorClass = isRunning
    ? "bg-emerald-950 text-emerald-300"
    : "bg-zinc-800 text-zinc-300";
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 whitespace-nowrap rounded-full font-medium cursor-pointer hover:opacity-80",
        colorClass,
        "px-2.5 py-0.5 text-xs"
      )}
      title={activeTask.preview || `Task: ${activeTask.status}`}
      onClick={(e) => { e.stopPropagation(); onOpenAgentTab?.(); }}
      role="button"
      tabIndex={0}
    >
      {isRunning && <Loader2 className="h-3 w-3 animate-spin" />}
      {text}
    </span>
  );
}

function CpuSparkline({ points }) {
  const coordinates = sparklineCoordinates(points);
  if (!coordinates.length) return null;
  const segments = [];
  for (const point of coordinates) {
    if (point.breakBefore || segments.length === 0) segments.push([]);
    segments[segments.length - 1].push(point);
  }
  return <svg width="72" height="22" viewBox="0 0 72 22" role="img" aria-label="CPU usage over the last hour" className="shrink-0">
    {segments.flatMap((segment, index) => segment.length === 1
      ? [<circle key={index} cx={segment[0].x} cy={segment[0].y} r="2" fill="currentColor" className="text-sky-400" />]
      : [<polyline key={index} points={segment.map(({ x, y }) => `${x},${y}`).join(" ")} fill="none" stroke="currentColor" strokeWidth="1.5" className="text-sky-400" />])}
  </svg>;
}

function MemoryUsage({ memory }) {
  const bar = memoryBarModel(memory);
  const value = formatMemory(memory?.workingSetBytes || 0);
  if (!bar) return <span className="whitespace-nowrap font-mono text-xs">{value}</span>;
  return <>
    {bar.hot && <span aria-label="Memory usage at or above 90%" className="text-amber-400">⚠</span>}
    <span className="inline-block h-2 w-20 overflow-hidden rounded-full bg-muted" aria-hidden="true">
      <span className={`block h-full ${bar.hot ? "bg-amber-400" : "bg-violet-400"}`} style={{ width: `${bar.percent}%` }} />
    </span>
    <span className="whitespace-nowrap font-mono text-xs">{value} <span className="text-muted-foreground">/ {formatMemory(memory.limitBytes)}</span></span>
  </>;
}
