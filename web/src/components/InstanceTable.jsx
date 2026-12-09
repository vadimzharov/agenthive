import React, { useState } from "react";
import { Pencil, Trash2, ExternalLink, KeyRound, Check, Copy, Archive, PencilRuler, UserPen, ArrowDownCircle, Lock, Power, Play, Loader2, ListChecks, CornerDownRight } from "lucide-react";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { Button } from "./ui/button";
import { PhaseBadge } from "./ui/badge";
import { stepSummary, stepProgress, statusReason, REASON_TONE, formatElapsed } from "./InstanceStatus";
import { useTicker } from "../lib/useTicker";
import { ModeIcon } from "./ui/mode-icon";
import { taskCompactLine } from "../lib/taskTimes";
import { RestartBadge } from "./RestartDialog";
import { taskChipText } from "../lib/taskHelpers";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { Input } from "./ui/input";
import { Field } from "./ui/label";
import { api } from "../lib/api";
import { cachedDefinition } from "../lib/agentDefinitions.js";
import { cn, describeUpdate } from "../lib/utils";
import { effectiveOwner, ownerLabel } from "../lib/owner";
import { extensionSurfaces, passwordButtons, passwordFor, SURFACE_AUTH, surfaceUrls } from "../lib/surfaceAuth";
import { instanceActions } from "../lib/instanceActions";
import { groupInstances } from "../lib/agenthiveAccess.js";
import { normalizeUserTags } from "./instance-dialog/tags.js";
import { TagChips } from "./TagChips";

// All agent types with AgentProfile.ConfigHomePath set -- see agents.go.
// Only offered for persistent-mode instances (task-mode has emptyDir).

export function InstanceTable({ instances, loading, error, onEdit, onDelete, onRestart, onOpenStatus, onOpenAgent, showOwners, onTransferOwner, onUpdate, onStopOrStart, canEdit, onRunTask, onOpenAgentTab, onTagsSaved, onTagClick }) {
  const canEditFn = typeof canEdit === "function" ? canEdit : null;
  const groupedRows = groupInstances(instances);
  if (error) {
    return <p className="text-sm text-destructive px-4 py-6">Failed to load: {error}</p>;
  }
  if (loading) {
    return <p className="text-sm text-muted-foreground px-4 py-6">Loading…</p>;
  }
  if (instances.length === 0) {
    return <p className="text-sm text-muted-foreground px-4 py-6">No instances yet.</p>;
  }

  return (
    <Table>
      <Thead>
        <Tr>
          <Th>Name</Th>
          <Th>Agent</Th>
          <Th>Phase</Th>
          <Th>Terminal</Th>
          <Th>WEB UI</Th>
          <Th>Other URLs</Th>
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
          />
          );
        })}
      </Tbody>
    </Table>
  );
}

// Which URL is the terminal and which is the agent's own web UI (issue
// #45). For agent types whose only UI is the ttyd terminal (Claude Code,
// Codex CLI -- AgentProfile.TerminalAlwaysOn), inst.url *is* that
// terminal and there's no web UI. The server reports that through
// TerminalAlwaysOn, or the `terminal` capability on opencode (only
// opencode may opt in; capabilities.go). surfaceUrls() picks the URL.
function rowUrls(inst) {
  const urls = surfaceUrls(inst);
  return { terminal: urls.terminal.href, webUi: urls.webUi.href };
}

// ExtensionUrls lists external extension capability URLs from generic surfaceUrls.
function ExtensionUrls({ inst }) {
  const surfaces = extensionSurfaces(inst);
  if (surfaces.length === 0) return <UrlActions href="" username={null} />;
  return (
    <div className="flex flex-col gap-1">
      {surfaces.map((surface) => (
        <div key={`${surface.capability}.${surface.key}`} className="flex flex-col">
          <span className="text-[11px] text-foreground/80">{surface.label}</span>
          <UrlActions href={surface.url} username={surface.username || "password only"} />
        </div>
      ))}
    </div>
  );
}

function InstanceRow({ inst, onEdit, onDelete, onRestart, onOpenStatus, onOpenAgent, showOwners, onTransferOwner, onUpdate, onStopOrStart, onRunTask, onOpenAgentTab, canEdit, onTagsSaved, onTagClick }) {
  const urls = rowUrls(inst);
  const authButtons = passwordButtons(inst);
  const actions = instanceActions(inst);
  // Only ever fetched on click, never as part of loading this row/table --
  // see Provisioner.GetPasswords's doc comment on why this is the one
  // deliberate exception to "a password never round-trips back out of
  // this dashboard". "copied"/"copyError" are transient, local to this
  // row, and reset on the next click rather than lingering.
  const [copying, setCopying] = useState(false);
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState("");
  const [saveConfigOpen, setSaveConfigOpen] = useState(false);
  const [saveConfigName, setSaveConfigName] = useState("");
  const [savingConfig, setSavingConfig] = useState(false);
  const [saveConfigError, setSaveConfigError] = useState("");
  const [transferOpen, setTransferOpen] = useState(false);
  const [transferOwner, setTransferOwner] = useState("");
  const [transferError, setTransferError] = useState("");
  const [transferring, setTransferring] = useState(false);
  const [tagEditorOpen, setTagEditorOpen] = useState(false);
  const [tagText, setTagText] = useState((inst.spec.tags || []).join(", "));
  const [tagError, setTagError] = useState("");
  const [savingTags, setSavingTags] = useState(false);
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

  async function handleCopyPassword(passwordKey) {
    setCopyError("");
    setCopying(passwordKey);
    try {
      const pw = await api.getInstancePasswords(inst.spec.id);
      await navigator.clipboard.writeText(passwordFor(pw, passwordKey));
      setCopied(passwordKey);
      setTimeout(() => setCopied(false), 2000);
    } catch (err) {
      setCopyError(err.message);
    } finally {
      setCopying(false);
    }
  }

  const ownerDisplay = ownerLabel(inst.spec.owner);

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

  return (
    <Tr>
      <Td className="font-medium">
        <div className="flex items-center gap-1.5">
          <ModeIcon instance={inst} />
          <button
            type="button"
            className="rounded-sm text-left text-foreground hover:text-accent hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50"
            title={`Open ${inst.spec.name}'s page`}
            onClick={() => onOpenAgent?.(inst)}
          >
            {inst._lineage?.child && <CornerDownRight className="mr-1 inline h-3.5 w-3.5 text-muted-foreground" aria-label="Child agent" />}
            {inst.spec.name}{inst._lineage?.orphan && <span className="ml-2 text-[10px] text-muted-foreground">parent deleted</span>}{inst.spec.deletionProtection && <span className="ml-1 inline-block" aria-label="Deletion protection enabled" title="Deletion protection is on"><Lock className="inline h-3 w-3 text-amber-400" /></span>}
            {inst._lineage?.child && <div className="text-[10px] text-muted-foreground">created by {inst._lineage.parent.spec.name}</div>}
          </button>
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
        <UrlActions href={urls.terminal} username={urls.terminal ? SURFACE_AUTH.tty.username : null} />
      </Td>
      <Td>
        <UrlActions href={urls.webUi} username={urls.webUi ? SURFACE_AUTH.ui.username : null} />
      </Td>
      <Td>
        <ExtensionUrls inst={inst} />
      </Td>
      <Td className="text-right">
        {/* Wraps instead of overflowing when the admin-only "Change owner" button
            makes the row too wide for the window (issue #230). */}
        <div className="flex flex-wrap items-center justify-end gap-2">
          {copyError && <span className="text-xs text-destructive">{copyError}</span>}
          {inst.spec.mode === "task" ? (
            <Button variant="secondary" size="sm" onClick={() => onOpenAgent?.(inst)}>
              View output
            </Button>
          ) : authButtons.map(({ label, passwordKey, usernames }) => {
            const buttonCopied = copied === passwordKey;
            const buttonCopying = copying === passwordKey;
            const visibleUsernames = [...new Set(usernames)];
            const usernameLabel = visibleUsernames.includes(null)
              ? "password only"
              : `user${visibleUsernames.length > 1 ? "s" : ""}: ${visibleUsernames.join(", ")}`;
            return (
              <span key={passwordKey} className="inline-flex items-center gap-1.5">
                {passwordKey === "browserPassword" && <span className="text-[10px] text-muted-foreground">user: admin</span>}
                <Button
                variant="secondary"
                size="sm"
                title={`${label}. ${usernameLabel}`}
                onClick={() => handleCopyPassword(passwordKey)}
                disabled={!!copying}
              >
                {buttonCopied ? <Check className="h-3.5 w-3.5" /> : <KeyRound className="h-3.5 w-3.5" />}
                {buttonCopied ? "Copied" : buttonCopying ? "Copying…" : label}
                </Button>
              </span>
            );
          })}
          {cachedDefinition(inst.spec.agentType)?.saveConfig?.enabled && inst.spec.mode !== "task" && (
            <Button
              variant="secondary"
              size="sm"
              disabled={!actions.saveConfigEnabled}
              title={!actions.saveConfigEnabled
                ? "Start the agent to save its config"
                : cachedDefinition(inst.spec.agentType)?.adapter === "opencode"
                  ? "Save this instance's config (agents, commands, plugins, themes) so a future instance can restore it -- does not include login or session history"
                  : "Save this instance's login + session history so a future instance can restore it"}
              onClick={openSaveConfig}
            >
              <Archive className="h-3.5 w-3.5" /> Save config
            </Button>
          )}
          {showOwners && (
            <Button variant="secondary" size="sm" onClick={() => { setTransferOwner(effectiveOwner(inst.spec.owner)); setTransferError(""); setTransferOpen(true); }}>
              <UserPen className="h-3.5 w-3.5" /> Change owner
            </Button>
          )}
          {inst.spec.mode !== "task" && onRunTask && (
            <Button
              variant="secondary"
              size="sm"
              disabled={!actions.podTabsEnabled}
              title={!actions.podTabsEnabled ? "Start the agent to run tasks" : "Run a detached task"}
              onClick={() => onRunTask(inst)}
            >
              <ListChecks className="h-3.5 w-3.5" /> Run task…
            </Button>
          )}
          {onStopOrStart && actions.stopStartAction ? (
            <Button variant="secondary" size="sm" onClick={() => onStopOrStart(actions.stopStartAction, inst)}>
              {actions.stopStartAction === "start"
                ? <><Play className="h-3.5 w-3.5" /> Start</>
                : <><Power className="h-3.5 w-3.5" /> Stop</>
              }
            </Button>
          ) : ["Stopping", "Starting"].includes(inst.phase) ? (
            <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              {inst.phase === "Stopping" ? "Stopping…" : "Starting…"}
            </span>
          ) : null}
          {canEdit && (
            <Button
              variant="ghost"
              size="icon"
              aria-label={`Edit tags for ${inst.spec.name}`}
              title={tagEditorOpen ? "Close tag editor" : "Edit tags"}
              onClick={(event) => {
                event.stopPropagation();
                setTagText((inst.spec.tags || []).join(", "));
                setTagError("");
                setTagEditorOpen((open) => !open);
              }}
            >
              <Pencil className="h-3.5 w-3.5" />
            </Button>
          )}
          <Button variant="secondary" size="sm" onClick={() => onEdit(inst)}>
            <Pencil className="h-3.5 w-3.5" /> Edit
          </Button>
          <span title={inst.spec.deletionProtection ? "Turn off deletion protection before deleting this agent" : undefined}>
            <Button variant="danger" size="sm" disabled={inst.spec.deletionProtection === true} onClick={() => onDelete(inst.spec.id)}>
              <Trash2 className="h-3.5 w-3.5" /> Delete
            </Button>
          </span>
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
                  required
                  value={transferOwner}
                  onChange={(e) => { setTransferOwner(e.target.value); setTransferError(""); }}
                  placeholder="local:bob"
                />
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
  return <div className="mt-1 text-xs text-muted-foreground">{line}</div>;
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

// Copy + Open icon buttons in place of the printed URL (issue #45), so
// long hostnames don't widen every row. The full URL stays in each
// button's tooltip and aria-label.
const ICON_BUTTON =
  "inline-flex h-7 w-7 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50";
// Same footprint as the Copy+Open pair below: two ICON_BUTTONs (w-7)
// plus the flex row's gap-0.5 (2 x 1.75rem + 0.125rem = 3.625rem, in rem so it
// tracks the root font size like they do), so a missing URL's dash sits centered
// under the icons in a mixed column (#247).
const ICON_PAIR = "inline-flex h-7 w-[3.625rem] items-center justify-center";

function UrlActions({ href, username }) {
  const [copied, setCopied] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);
  if (!href) {
    return (
      <span className={cn(ICON_PAIR, "text-muted-foreground")}>
        <span aria-hidden="true">—</span>
        <span className="sr-only">No URL</span>
      </span>
    );
  }

  async function handleCopy() {
    setCopyFailed(false);
    try {
      await navigator.clipboard.writeText(href);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopyFailed(true);
      setTimeout(() => setCopyFailed(false), 2000);
    }
  }

  const copyLabel = copyFailed ? `Couldn't copy ${href}` : copied ? `Copied ${href}` : `Copy ${href}`;
  return (
    <div className="flex flex-wrap items-center gap-1">
      <span className="text-[10px] text-muted-foreground">{username === "password only" ? username : `user: ${username}`}</span>
      <div className="flex items-center gap-0.5">
        <button type="button" className={cn(ICON_BUTTON, copyFailed && "text-destructive")} title={copyLabel} aria-label={copyLabel} onClick={handleCopy}>
          {copied ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <Copy className="h-3.5 w-3.5" />}
        </button>
        <a href={href} target="_blank" rel="noopener" className={ICON_BUTTON} title={`Open ${href}`} aria-label={`Open ${href}`}>
          <ExternalLink className="h-3.5 w-3.5" />
        </a>
      </div>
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
