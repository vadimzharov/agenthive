import React, { useEffect, useMemo, useState } from "react";
import { Plus, RotateCw, X } from "lucide-react";
import { Button } from "./ui/button";
import { Card } from "./ui/card";
import { InstanceTable } from "./InstanceTable";
import { HiveMap } from "./HiveMap";
import { InstanceDialog } from "./InstanceDialog";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { RestartDialog } from "./RestartDialog";
import { api } from "../lib/api";
import { cn } from "../lib/utils";
import { effectiveOwner, ownerLabel } from "../lib/owner";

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
  onViewTaskOutput,
  onOpenStatus,
  onOpenAgent,
  showOwners,
  onTransferOwner,
  user,
}) {
  const [instanceDialogOpen, setInstanceDialogOpen] = useState(false);
  const [editingInstance, setEditingInstance] = useState(null);
  const [view, setView] = useState("table");
  const [showFinishedTasks, setShowFinishedTasks] = useState(true);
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

  const ownerFilteredInstances = useMemo(() => {
    if (!ownerFilteringEnabled || effectiveOwnerFilter === "all") return filteredInstances;
    if (effectiveOwnerFilter === "mine") {
      return filteredInstances.filter((i) => effectiveOwner(i.spec.owner) === effectiveOwner(user?.subject));
    }
    if (effectiveOwnerFilter === "unowned") return filteredInstances.filter((i) => effectiveOwner(i.spec.owner) === "none:");
    return filteredInstances.filter((i) => effectiveOwner(i.spec.owner) === effectiveOwnerFilter);
  }, [filteredInstances, effectiveOwnerFilter, ownerFilteringEnabled, user]);
  const displayedInstances = ownerFilteringEnabled ? ownerFilteredInstances : filteredInstances;
  const noAgentsForOwner = ownerFilteringEnabled && effectiveOwnerFilter !== "all" && displayedInstances.length === 0;

  function openCreate() {
    setEditingInstance(null);
    setInstanceDialogOpen(true);
  }
  function openEdit(inst) {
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
  async function confirmDelete() {
    await api.deleteInstance(deleteTarget.spec.id);
    await onRefresh();
  }

  return (
    <div>
      <div className="flex items-center justify-between mb-6">
        <div>
          <h2 className="text-lg font-semibold">Agents</h2>
          <p className="text-sm text-muted-foreground mt-0.5">
            Every provisioned agent instance -- one Helm release and isolated namespace each.
          </p>
        </div>
        <div className="flex items-center gap-3">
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
          {finishedTaskCount > 0 && (
            <label className="flex items-center gap-1.5 text-xs text-muted-foreground cursor-pointer select-none whitespace-nowrap" title="Hide completed (Succeeded or Failed) task instances">
              <input
                type="checkbox"
                aria-label="Show finished tasks"
                checked={showFinishedTasks}
                onChange={(e) => setShowFinishedTasks(e.target.checked)}
                className="rounded border-border"
              />
              Show finished tasks
              {!showFinishedTasks && <span className="text-muted-foreground/70">({finishedTaskCount} hidden)</span>}
            </label>
          )}
           {ownerFilteringEnabled && (
            <select
              value={effectiveOwnerFilter}
              onChange={(e) => setOwnerFilter(e.target.value)}
              className="text-xs rounded-md border border-border bg-background px-2 py-1.5 text-muted-foreground focus:outline-none focus:ring-1 focus:ring-accent"
              aria-label="Filter by owner"
            >
              <option value="all">All owners</option>
              <option value="mine">Mine</option>
              <option value="unowned">Unowned</option>
              {uniqueOwners.map((o) => (
                <option key={o} value={o}>{ownerLabel(o)}</option>
              ))}
            </select>
          )}
          <Button onClick={openCreate}>
            <Plus className="h-4 w-4" /> New instance
          </Button>
        </div>
      </div>

      {createError && (
        <div className="mb-4 flex items-start justify-between gap-3 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          <span>{createError}</span>
          <button type="button" onClick={onDismissCreateError} className="shrink-0 hover:opacity-70">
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

      {noAgentsForOwner ? (
        <Card className="overflow-hidden">
          <p className="text-sm text-muted-foreground px-4 py-6">No agents for this owner</p>
        </Card>
      ) : view === "table" ? (
        <Card className="overflow-hidden">
           <InstanceTable
            instances={displayedInstances}
            loading={loading}
            error={error}
            onEdit={openEdit}
            onDelete={handleDelete}
            onViewTaskOutput={onViewTaskOutput}
            onRestart={setRestartTarget}
            onOpenStatus={onOpenStatus}
            onOpenAgent={onOpenAgent}
            showOwners={showOwners}
            onTransferOwner={onTransferOwner}
          />
        </Card>
      ) : (
        // min-h-[70vh], not a fixed px height -- the map scatters
        // clusters across whatever room it actually gets (see
        // HiveMap's computeScatter), so it just needs enough room to
        // make that worthwhile instead of being capped to one
        // cluster's height the way a plain flex-wrap row would be.
        <Card className="min-h-[70vh]">
          <HiveMap
            instances={displayedInstances}
            loading={loading}
            error={error}
            onSelect={openEdit}
            onRestart={setRestartTarget}
          />
        </Card>
      )}

      <InstanceDialog
        onCreate={handleCreate}
        open={instanceDialogOpen}
        onOpenChange={setInstanceDialogOpen}
        instance={editingInstance}
        onSaved={handleSaved}
        onApplyingInBackground={() => onRefresh()}
        user={user}
      />

      <ConfirmDialog
        open={!!deleteTarget}
        onOpenChange={(v) => !v && setDeleteTarget(null)}
        title={`Delete "${deleteTarget?.spec.name ?? ""}"?`}
        description={
          deleteTarget?.spec.volumeRetentionPolicy === "retain"
            ? "This deletes the instance and its namespace. The PVs backing config, data, workspace and code-server-data will be retained (Released) and can be recovered with kubectl. Build cache and local registry PVs are deleted permanently."
            : "This permanently deletes its namespace, all its PVCs (session history, workspace repos), and is NOT recoverable."
        }
        onConfirm={confirmDelete}
      />

      <RestartDialog
        instance={restartTarget}
        onOpenChange={(v) => !v && setRestartTarget(null)}
        onRestarted={handleRestarted}
      />
    </div>
  );
}
