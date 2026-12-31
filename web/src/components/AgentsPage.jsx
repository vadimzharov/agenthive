import React, { useEffect, useMemo, useState } from "react";
import { Plus, RotateCw, X, ArrowDownCircle, AlertTriangle } from "lucide-react";
import { Button } from "./ui/button";
import { Card } from "./ui/card";
import { PageHeader } from "./ui/PageHeader";
import { InstanceTable } from "./InstanceTable";
import { HiveMap } from "./HiveMap";
import { InstanceDialog } from "./InstanceDialog";
import { DeleteInstanceDialog } from "./DeleteInstanceDialog.jsx";
import { RestartDialog } from "./RestartDialog";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { Checkbox } from "./ui/checkbox";
import { UpdateDialog } from "./UpdateDialog";
import { AgentBackupDialog } from "./AgentBackupDialog.jsx";
import { StopStartDialog } from "./StopStartDialog";
import { api } from "../lib/api";
import { quotaLabel } from "../lib/agentQuota.js";
import { updateAllDialogView } from "./updateAllDialog.js";
import { cn } from "../lib/utils";
import { effectiveOwner, ownerLabel } from "../lib/owner";
import { TagFilterBar } from "./TagFilterBar";
import { AskHelperControl } from "./helper/AskHelperControl.jsx";
import { filterAgents, readTagState, writeTagState } from "../lib/tagFilter.js";
import { openQuestionsByAgent } from "../lib/chat.js";

function canEditInstance(inst, user, showOwners) {
  if (showOwners) return true;
  return effectiveOwner(inst.spec.owner) === "none:" || effectiveOwner(inst.spec.owner) === effectiveOwner(user?.subject);
}

// instances/loading/error/onRefresh come from App.jsx now, not a local
// fetch here -- the sidebar's per-instance nav list reads the same list,
// and a create/delete here needs to reach it too. onCreate/createError/
// onDismissCreateError: Create itself now also lives in App.jsx (see its
// handleCreate) -- this page never calls api.createInstance directly, so
// the optimistic "Provisioning" row survives even if this page unmounts
// mid-request (navigating away and back).
export function AgentsPage({
  instances,
  loading,
  error,
  onRefresh,
  onCreate,
  createError,
  onDismissCreateError,
  onOpenStatus,
  onOpenAgent,
  onOpenAgentTab,
  onNavigate,
  showOwners,
  onTransferOwner,
  user,
  authMode,
  onCreateHelper,
  agentNotFound,
  onDismissAgentNotFound,
  initialTemplate,
  onHelperTemplateOpened,
  openChatQuestions,
  chatStatus,
}) {
  const [instanceDialogOpen, setInstanceDialogOpen] = useState(false);
  const [dialogTemplate, setDialogTemplate] = useState(null);
  const [quota, setQuota] = useState(null);
  useEffect(() => {
    let live = true;
    api.getQuota().then((value) => { if (live) setQuota(value); }).catch(() => { if (live) setQuota(null); });
    return () => { live = false; };
  }, [instances]);
  const [metricsRows, setMetricsRows] = useState(null);
  useEffect(() => {
    let live = true;
    api.getMetricsSummary().then((summary) => {
      if (!live) return;
      if (!summary?.enabled || !summary?.available || !Array.isArray(summary.rows)) {
        setMetricsRows(null);
        return;
      }
      setMetricsRows(Object.fromEntries(summary.rows.map((row) => [row.id, row])));
    }).catch(() => { if (live) setMetricsRows(null); });
    return () => { live = false; };
  }, [instances]);
  const [tagState, setTagState] = useState(() => {
    let stored = null;
    try {
      stored = localStorage.getItem("agentTagFilters");
    } catch {
      // Storage may be unavailable in private browsing.
    }
    return readTagState(window.location.search, stored);
  });
  const [runningOnly, setRunningOnly] = useState(false);
  const [notDeployedOnly, setNotDeployedOnly] = useState(false);
  const addTagFilter = (tag) => setTagState((state) => ({ ...state, tags: state.tags.includes(tag) ? state.tags : [...state.tags, tag] }));
  useEffect(() => {
    const update = () => setTagState(readTagState(window.location.search, null));
    window.addEventListener("popstate", update);
    return () => window.removeEventListener("popstate", update);
  }, []);
  useEffect(() => {
    const query = writeTagState(window.location.search, tagState);
    window.history.replaceState(
      window.history.state,
      "",
      `${window.location.pathname}${query ? `?${query}` : ""}${window.location.hash}`,
    );
  }, [tagState]);
  const [editingInstance, setEditingInstance] = useState(null);
  useEffect(() => {
    if (!initialTemplate) return;
    setEditingInstance(null);
    setDialogTemplate(initialTemplate);
    setInstanceDialogOpen(true);
    onHelperTemplateOpened?.();
  }, [initialTemplate, onHelperTemplateOpened]);
  const [view, setView] = useState(() => {
    if (typeof localStorage !== "undefined") {
      try {
        const v = localStorage.getItem("agentsView");
        if (v === "table" || v === "hive") return v;
      } catch { /* noop */ }
    }
    return "table";
  });
  const [showFinishedTasks, setShowFinishedTasks] = useState(() => {
    if (typeof localStorage !== "undefined") {
      try {
        const v = localStorage.getItem("showFinishedTasks");
        return v !== "false";
      } catch { /* noop */ }
    }
    return true;
  });
  const [deleteTarget, setDeleteTarget] = useState(null); // full instance object
  const [restartTarget, setRestartTarget] = useState(null);
  // Owner filter for admins (issue #230)
  const [ownerFilter, setOwnerFilter] = useState(() => {
    if (typeof localStorage !== "undefined") {
      try { return localStorage.getItem("ownerFilter") || "all"; } catch { /* noop */ }
    }
    return "all";
  });
  // Name of an instance whose last save left it restart-pending -- shown
  // as a note above the table/Hive until dismissed or restarted.
  const [savedPendingName, setSavedPendingName] = useState("");
  // Set when a save replaced a pod that was stuck on the old template
  // (issue #37) -- { name, pods: [{pod, reason}] }, shown until dismissed.
  const [savedReplaced, setSavedReplaced] = useState(null);
  // Update available filter and bulk update (issue #240)
  const [showUpdateFilter, setShowUpdateFilter] = useState(false);
  const [updateAllOpen, setUpdateAllOpen] = useState(false);
  const [updateAllRestart, setUpdateAllRestart] = useState(false);
  const [includeOpencodeV1ToV2, setIncludeOpencodeV1ToV2] = useState(false);
  const [updateAllPending, setUpdateAllPending] = useState(false);
  const [updateAllResults, setUpdateAllResults] = useState(null);
  const [updateAllSnapshot, setUpdateAllSnapshot] = useState([]);
  const [stopStartTarget, setStopStartTarget] = useState(null);
  const [stopStartAction, setStopStartAction] = useState(null);

  // Filter finished tasks when toggle is off.
  const finishedTaskCount = useMemo(
    () => instances.filter((i) => i.spec.mode === "task" && (i.phase === "Succeeded" || i.phase === "Failed")).length,
    [instances]
  );
  const filteredInstances = useMemo(
    () =>
      showFinishedTasks
        ? instances
        : instances.filter(
            (i) => !(i.spec.mode === "task" && (i.phase === "Succeeded" || i.phase === "Failed"))
          ),
    [instances, showFinishedTasks]
  );
  const uniqueOwners = useMemo(() => {
    const set = new Set(instances.map((i) => effectiveOwner(i.spec.owner)));
    return [...set].filter((o) => o !== "none:").sort();
  }, [instances]);

  const validOwnerFilters = new Set(["all", "mine", "unowned", ...uniqueOwners]);
  const effectiveOwnerFilter = validOwnerFilters.has(ownerFilter) ? ownerFilter : "all";
  const ownerFilteringEnabled = showOwners && user?.mode !== "none";

  // Persist owner filter to localStorage (runs after effectiveOwnerFilter is defined).
  useEffect(() => {
    try { localStorage.setItem("ownerFilter", effectiveOwnerFilter); } catch { /* noop */ }
  }, [effectiveOwnerFilter]);

  // Persist view and showFinishedTasks to localStorage.
  useEffect(() => {
    try { localStorage.setItem("agentsView", view); } catch { /* noop */ }
  }, [view]);
  useEffect(() => {
    try { localStorage.setItem("showFinishedTasks", String(showFinishedTasks)); } catch { /* noop */ }
  }, [showFinishedTasks]);

  const ownerFilteredInstances = useMemo(() => {
    if (!ownerFilteringEnabled || effectiveOwnerFilter === "all") return filteredInstances;
    if (effectiveOwnerFilter === "mine") {
      return filteredInstances.filter((i) => effectiveOwner(i.spec.owner) === effectiveOwner(user?.subject));
    }
    if (effectiveOwnerFilter === "unowned") return filteredInstances.filter((i) => effectiveOwner(i.spec.owner) === "none:");
    return filteredInstances.filter((i) => effectiveOwner(i.spec.owner) === effectiveOwnerFilter);
  }, [filteredInstances, effectiveOwnerFilter, ownerFilteringEnabled, user]);
  const displayedInstances = ownerFilteringEnabled ? ownerFilteredInstances : filteredInstances;
  const notDeployedCount = displayedInstances.filter((instance) => instance.phase === "NotDeployed").length;
  const taggedInstances = useMemo(
    () => filterAgents(displayedInstances, { ...tagState, runningOnly, notDeployedOnly }),
    [displayedInstances, tagState, runningOnly, notDeployedOnly],
  );
  const noAgentsForOwner = ownerFilteringEnabled && effectiveOwnerFilter !== "all" && displayedInstances.length === 0;

  // Outdated agents count (issue #240)
  const outdatedInstances = useMemo(
    () => displayedInstances.filter((i) => (i.updateAvailable || i.skillsOutdated?.length > 0) && i.spec.mode !== "task"),
    [displayedInstances]
  );
  const updateFilteredInstances = useMemo(
    () => (showUpdateFilter ? outdatedInstances : displayedInstances).filter((i) => taggedInstances.includes(i)),
    [showUpdateFilter, outdatedInstances, displayedInstances, taggedInstances]
  );
  const openQuestionsMap = useMemo(
    () => openQuestionsByAgent(openChatQuestions),
    [openChatQuestions]
  );
  const updateAllView = updateAllDialogView(updateAllResults);

  function openCreate() {
    setEditingInstance(null);
    setDialogTemplate(null);
    setInstanceDialogOpen(true);
  }
  function openEdit(inst) {
    setDialogTemplate(null);
    setEditingInstance(inst);
    setInstanceDialogOpen(true);
  }
  async function handleSaved(updated) {
    setInstanceDialogOpen(false);
    const pending = updated?.restartPending && updated.spec.mode !== "task";
    setSavedPendingName(pending ? updated.spec.name : "");
    const replaced = updated?.replacedStuckPods || [];
    setSavedReplaced(replaced.length ? { name: updated.spec.name, pods: replaced } : null);
    if (pending) setRestartTarget(updated);
    await onRefresh();
  }
  async function handleRestarted() {
    setSavedPendingName("");
    await onRefresh();
  }
  function handleCreate(payload) {
    setInstanceDialogOpen(false);
    onCreate(payload);
  }
  function handleDelete(id) {
    setDeleteTarget(instances.find((i) => i.spec.id === id) || null);
  }
  function handleStopOrStart(action, inst) {
    setStopStartAction(action);
    setStopStartTarget(inst);
  }

  // Update handlers (issue #240)
  const [singleUpdateTarget, setSingleUpdateTarget] = useState(null);
  const [upgradeBackupTarget, setUpgradeBackupTarget] = useState(null);
  async function handleUpdateAll() {
    setUpdateAllPending(true);
    setUpdateAllResults(null);
    try {
      const res = await api.triggerUpdateAll(updateAllRestart, !includeOpencodeV1ToV2);
      setUpdateAllResults(res);
      await onRefresh();
    } catch (err) {
      setUpdateAllResults({ results: [{ error: err.message }], updated: 0, skipped: 0, errors: 1 });
    } finally {
      setUpdateAllPending(false);
    }
  }

  return (
    <div>
      <PageHeader title="Agents" subtitle="Each agent runs in its own isolated environment." actions={
        <>

          <label className="flex items-center gap-1.5 text-xs text-muted-foreground cursor-pointer select-none whitespace-nowrap" title={finishedTaskCount === 0 ? "No finished tasks" : "Hide completed (Succeeded or Failed) task instances"}>
            <input
              type="checkbox"
              aria-label="Show finished tasks"
              checked={showFinishedTasks}
              disabled={finishedTaskCount === 0}
              onChange={(e) => setShowFinishedTasks(e.target.checked)}
              className="rounded border-border"
            />
            Show finished tasks
            <span className={cn("text-muted-foreground/70 tabular-nums", (showFinishedTasks || finishedTaskCount === 0) && "invisible")}>
              ({finishedTaskCount} hidden)
            </span>
          </label>
          <label className="flex items-center gap-1.5 text-xs text-muted-foreground cursor-pointer select-none whitespace-nowrap">
            <input type="checkbox" aria-label="Running only" checked={runningOnly} onChange={(e) => setRunningOnly(e.target.checked)} className="rounded border-border" />
            Running
          </label>
          <label className="flex items-center gap-1.5 text-xs text-muted-foreground cursor-pointer select-none whitespace-nowrap">
            <input type="checkbox" aria-label="Not deployed" checked={notDeployedOnly} disabled={notDeployedCount === 0} onChange={(e) => setNotDeployedOnly(e.target.checked)} className="rounded border-border" />
            Not deployed <span className="tabular-nums">({notDeployedCount})</span>
          </label>

          <div className="flex rounded-md border border-border overflow-hidden">
            <button
              type="button"
              onClick={() => setView("table")}
              className={cn(
                "px-3 py-1.5 text-xs font-medium",
                view === "table" ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:bg-muted"
              )}
            >
              Table
            </button>
            <button
              type="button"
              onClick={() => setView("hive")}
              className={cn(
                "px-3 py-1.5 text-xs font-medium",
                view === "hive" ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:bg-muted"
              )}
            >
              Hive
            </button>
          </div>
          <Button onClick={openCreate}><Plus className="h-4 w-4" /> New instance</Button>
          <AskHelperControl isAdmin={authMode === "none" || user?.role === "admin"} onCreateHelper={onCreateHelper} placeID="agents/list" conversationKey="agents-list" values={{ agentCount: instances.length, message: error || createError }} />
        </>
      } />
      {quotaLabel(quota) && <p className="-mt-4 mb-4 text-xs text-muted-foreground" aria-live="polite">{quotaLabel(quota)}</p>}

      {createError && (
        <div className="mb-4 flex items-start justify-between gap-3 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          <span>{createError}</span>
          <button type="button" onClick={onDismissCreateError} className="shrink-0 hover:opacity-70">
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      )}

      <TagFilterBar instances={displayedInstances} allInstances={instances} selected={tagState.tags} onChange={(tags) => setTagState((state) => ({ ...state, tags }))} query={tagState.query} onQueryChange={(query) => setTagState((state) => ({ ...state, query }))} ownerFilter={effectiveOwnerFilter} onOwnerFilterChange={setOwnerFilter} ownerFilteringEnabled={ownerFilteringEnabled} uniqueOwners={uniqueOwners} user={user} />

      {agentNotFound && (
        <div className="mb-4 flex items-start justify-between gap-3 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-300">
          <span>{agentNotFound}</span>
          <button type="button" onClick={onDismissAgentNotFound} className="shrink-0 hover:opacity-70">
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      )}

      {savedPendingName && (
        <div className="mb-4 flex items-start justify-between gap-3 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-300">
          <span className="inline-flex items-center gap-1.5">
            <RotateCw className="h-3.5 w-3.5 shrink-0" />
            Saved "{savedPendingName}". Some changes only apply after a restart -- use its "Restart pending" badge when
            convenient.
          </span>
          <button type="button" onClick={() => setSavedPendingName("")} className="shrink-0 hover:opacity-70">
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      )}

      {savedReplaced && (
        <div className="mb-4 flex items-start justify-between gap-3 rounded-md border border-sky-500/30 bg-sky-500/10 px-3 py-2 text-sm text-sky-300">
          <span className="inline-flex items-center gap-1.5">
            <RotateCw className="h-3.5 w-3.5 shrink-0" />
            Saved "{savedReplaced.name}". Restarted its stuck pod to apply the update (
            {savedReplaced.pods.map((r) => `${r.pod}: ${r.reason}`).join("; ")}).
          </span>
          <button type="button" onClick={() => setSavedReplaced(null)} className="shrink-0 hover:opacity-70">
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      )}

      {outdatedInstances.length > 0 && (
        <div className="mb-3 flex items-center gap-3">
          <span className="text-xs text-amber-300">
            {outdatedInstances.length} agent{outdatedInstances.length !== 1 ? "s" : ""} have updates available
          </span>
          <label className="flex items-center gap-1.5 text-xs text-muted-foreground cursor-pointer select-none">
            <input
              type="checkbox"
              checked={showUpdateFilter}
              onChange={(e) => setShowUpdateFilter(e.target.checked)}
              className="rounded border-border"
            />
            Show only outdated
          </label>
          <Button variant="secondary" size="sm" onClick={() => { setUpdateAllSnapshot(outdatedInstances); setUpdateAllOpen(true); setUpdateAllRestart(false); setIncludeOpencodeV1ToV2(false); setUpdateAllResults(null); }}>
            <ArrowDownCircle className="h-3.5 w-3.5" /> Update all
          </Button>
        </div>
      )}

      {noAgentsForOwner ? (
        <Card className="overflow-hidden">
          <p className="text-sm text-muted-foreground px-4 py-6">No agents for this owner</p>
        </Card>
      ) : view === "table" ? (
        <Card className="overflow-hidden">
           <InstanceTable
            instances={updateFilteredInstances}
            onNavigate={onNavigate}
            loading={loading}
            error={error}
            onEdit={openEdit}
            onDelete={handleDelete}
             onRestart={setRestartTarget}
            onOpenStatus={onOpenStatus}
            onOpenAgent={onOpenAgent}
             onRunTask={(inst) => onOpenAgentTab?.(inst, "tasks")}
            onOpenAgentTab={onOpenAgentTab}
             showOwners={showOwners}

            onTransferOwner={onTransferOwner}
            onTagsSaved={onRefresh}
            onTagClick={addTagFilter}
            onUpdate={setSingleUpdateTarget}
            onStopOrStart={handleStopOrStart}
            canEdit={(inst) => canEditInstance(inst, user, showOwners)}
            filtersActive={tagState.tags.length > 0 || tagState.query || runningOnly || notDeployedOnly || showUpdateFilter || (ownerFilteringEnabled && effectiveOwnerFilter !== "all") || !showFinishedTasks}
            onClearFilters={() => { setTagState({ tags: [], query: "" }); setRunningOnly(false); setNotDeployedOnly(false); setShowUpdateFilter(false); if (ownerFilteringEnabled) setOwnerFilter("all"); setShowFinishedTasks(true); }}
            metricsRows={metricsRows}
            user={user}
            onRestartAgent={onRefresh}
            openQuestionsMap={openQuestionsMap}
          />
        </Card>
      ) : (
        // min-h-[70vh], not a fixed px height -- the map lays clusters
        // out in whatever room it actually gets (see hiveLayout.js). The
        // card is a flex column so the map (flex-1) fills all of it: the
        // map's own h-full can't resolve against a min-height alone, and
        // it used to stop at its 560px minimum inside a taller card.
        <Card className="flex min-h-[70vh] flex-col">
          <HiveMap
            instances={updateFilteredInstances}
            loading={loading}
            error={error}
            onSelect={(inst) => onOpenAgent(inst)}
            onOpenAgentTab={onOpenAgentTab}
            onRestart={setRestartTarget}
            onUpdate={setSingleUpdateTarget}
            onTagClick={addTagFilter}
          />
        </Card>
      )}

      <InstanceDialog
        onCreate={handleCreate}
        open={instanceDialogOpen}
        onOpenChange={(next) => { setInstanceDialogOpen(next); if (!next) setDialogTemplate(null); }}
        instance={editingInstance}
        initialTemplate={dialogTemplate}
        onSaved={handleSaved}
        onApplyingInBackground={() => onRefresh()}
        user={user}
        authMode={authMode}
        onNavigate={onNavigate}
        instances={instances}
      />

      <DeleteInstanceDialog instance={deleteTarget} open={!!deleteTarget} onOpenChange={(open) => !open && setDeleteTarget(null)} onDeleted={onRefresh} chatStatus={chatStatus} />

      <RestartDialog
        instance={restartTarget}
        onOpenChange={(v) => !v && setRestartTarget(null)}
        onRestarted={handleRestarted}
        onBackUp={() => setUpgradeBackupTarget(restartTarget)}
      />

      {/* Update all confirmation dialog (issue #240) */}
      <Dialog open={updateAllOpen} onOpenChange={(v) => !updateAllPending && setUpdateAllOpen(v)}>
        <DialogContent>
          <DialogHeader title={updateAllView.title} />
          <DialogBody>
            {updateAllResults ? (
              <>
                <p className="text-sm mb-2">
                  {updateAllView.summary}
                </p>
                <div className="text-xs space-y-1 max-h-48 overflow-y-auto">
                  {(updateAllResults.results || []).map((r, i) => (
                    <div key={i} className={r.updated ? "text-emerald-300" : r.skipped ? "text-muted-foreground" : "text-destructive"}>
                      {r.name || "Update request"}: {r.updated ? "updated" : r.skipped ? `skipped (${r.reason})` : r.error || "failed"}
                    </div>
                  ))}
                </div>
              </>
            ) : (
              <>
                {(() => {
                  const moving = updateAllSnapshot.filter((i) => i.agentImageChange?.warning?.code === "opencode-v1-to-v2");
                  const staying = updateAllSnapshot.filter((i) => i.agentImageChange?.warning?.code !== "opencode-v1-to-v2");
                  return <>
                    {staying.length > 0 && <>
                      <p className="text-sm mb-2">The following {staying.length} agents have updates available:</p>
                      <ul className="mb-3 list-disc pl-5 text-sm text-muted-foreground max-h-32 overflow-y-auto">
                        {staying.map((i) => {
                          const reasons = [...(i.updateAvailable?.reasons || []), ...(i.skillsOutdated?.length ? [`Skills: ${i.skillsOutdated.join(", ")}`] : []), ...(i.agentImageChange?.warning?.code === "opencode-version-unknown" ? ["OpenCode version can't be determined"] : [])];
                          return <li key={i.spec.id} className="py-0.5"><span className="font-medium">{i.spec.name}</span>: {reasons.join(", ") || "Update available"}</li>;
                        })}
                      </ul>
                    </>}
                    {moving.length > 0 && <>
                      <ul className="mb-2 list-disc pl-5 text-xs text-muted-foreground">{moving.map((i) => <li key={i.spec.id}>{i.spec.name}</li>)}</ul>
                      <label className="flex items-center gap-2 text-sm mb-2"><Checkbox checked={includeOpencodeV1ToV2} onCheckedChange={(v) => setIncludeOpencodeV1ToV2(v === true)} />Also move these {moving.length} agent{moving.length === 1 ? "" : "s"} to opencode 2.x</label>
                    </>}
                  </>;
                })()}
                <p className="text-xs text-amber-300 mb-2">
                  <AlertTriangle className="h-3.5 w-3.5 inline mr-1" />
                  Agent pods keep running their current version until restarted (they will show Restart pending).
                </p>
                <label className="flex items-center gap-2 text-sm mb-1">
                  <Checkbox checked={updateAllRestart} onCheckedChange={(v) => setUpdateAllRestart(v === true)} />
                  Also restart them (ends their live sessions)
                </label>
              </>
            )}
          </DialogBody>
          <DialogFooter>
            {updateAllResults ? (
              <Button type="button" onClick={() => setUpdateAllOpen(false)}>Close</Button>
            ) : (
              <>
                <Button type="button" variant="secondary" onClick={() => setUpdateAllOpen(false)} disabled={updateAllPending}>
                  Cancel
                </Button>
                <Button type="button" onClick={handleUpdateAll} disabled={updateAllPending}>
                  {updateAllPending ? "Updating…" : "Update all"}
                </Button>
              </>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Single agent update confirmation dialog (issue #240) */}
      <UpdateDialog
        open={!!singleUpdateTarget}
        onOpenChange={(v) => !v && setSingleUpdateTarget(null)}
        instance={singleUpdateTarget}
        onUpdated={() => { setSingleUpdateTarget(null); onRefresh(); }}
        onBackUp={() => setUpgradeBackupTarget(singleUpdateTarget)}
      />
      <AgentBackupDialog instance={upgradeBackupTarget} open={!!upgradeBackupTarget} onOpenChange={(v) => !v && setUpgradeBackupTarget(null)} />
      <StopStartDialog
        open={!!stopStartTarget}
        onOpenChange={(v) => !v && setStopStartTarget(null)}
        instance={stopStartTarget}
        action={stopStartAction}
        onNavigate={onNavigate}
        onBackUp={() => setUpgradeBackupTarget(stopStartTarget)}
        onDone={() => { setStopStartTarget(null); onRefresh(); }}
      />
    </div>
  );
}
