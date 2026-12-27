import React, { useCallback, useEffect, useRef, useState } from "react";
import { Play, Loader2, Square, Clock, XCircle, CheckCircle, RotateCw, Trash2, GitBranch } from "lucide-react";
import { Button } from "./ui/button";
import { api } from "../lib/api";
import { formatDuration, formatShortTime, formatLocalTime } from "../lib/taskTimes";
import { DOCS } from "../lib/docsLinks";
import { STATUS_STYLES, formatTaskDuration, stripAnsi, taskSourceLabel } from "../lib/taskHelpers";
import { canContinueTask } from "../lib/taskActions";
import { formatAutoContinueSummary, stopReasonMayBeUnfinished } from "../lib/autoContinue";
import { HandoffBadge, HandoffPanel } from "./handoffs/HandoffPanel";

// TasksTab: shows running task with live log, queue, and history.
export function TasksTab({ instance, onRunTask, onRefresh, definition }) {
  const [tasks, setTasks] = useState([]);
  const [loading, setLoading] = useState(true);
  const [selectedTask, setSelectedTask] = useState(null);
  const [logText, setLogText] = useState("");
  const [logLoading, setLogLoading] = useState(false);
  const [cancellingId, setCancellingId] = useState(null);
  const [actionError, setActionError] = useState("");
  const [selectedHandoff, setSelectedHandoff] = useState(null);
  const logRef = useRef(null);
  const abortRef = useRef(null);
  const selectedTaskRef = useRef(selectedTask);
  selectedTaskRef.current = selectedTask;

  const instanceId = instance?.spec.id;

  // Poll tasks list.
  const pollTasks = useCallback(async () => {
    if (!instanceId) return;
    try {
      const list = await api.listTasks(instanceId);
      setTasks(list);
      const current = selectedTaskRef.current;
      const latestSelected = current && list.find((t) => t.id === current.id);
      if (latestSelected && latestSelected.status !== current.status) {
        setSelectedTask(latestSelected);
      }
      const running = list.find((t) => t.status === "Running");
      if (running && (!current || current.status === "Running")) {
        setSelectedTask(running);
      }
      if (latestSelected && latestSelected.status !== current?.status && ["Succeeded", "Failed", "Cancelled"].includes(latestSelected.status)) {
        api.getTaskOutput(instanceId, latestSelected.id)
          .then((output) => setLogText(output || ""))
          .catch(() => setLogText(""));
      }
    } catch {
      // Silently fail; poll will retry.
    } finally {
      setLoading(false);
    }
  }, [instanceId]);

  useEffect(() => {
    if (!instanceId || !selectedTask) { setSelectedHandoff(null); return; }
    let live = true;
    api.getTaskHandoff(instanceId, selectedTask.id).then((value) => { if (live) setSelectedHandoff(value); }).catch(() => { if (live) setSelectedHandoff(null); });
    return () => { live = false; };
  }, [instanceId, selectedTask?.id, selectedTask?.status]);

  useEffect(() => {
    pollTasks();
    const id = setInterval(pollTasks, 3000);
    return () => clearInterval(id);
  }, [pollTasks]);

  // Stream live log for running task.
  useEffect(() => {
    if (!selectedTask || selectedTask.status !== "Running" || !instanceId) return;
    // Abort previous stream.
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setLogLoading(true);
    setLogText("");

    const stream = api.streamTaskLogs(instanceId, selectedTask.id, { signal: controller.signal });
    (async () => {
      try {
        for await (const chunk of stream) {
          if (controller.signal.aborted) break;
          setLogText((prev) => chunk.replace ? chunk.lines : prev + chunk.lines);
        }
      } catch (e) {
        if (e.name !== "AbortError") {
          await pollTasks();
        }
      } finally {
        setLogLoading(false);
        if (!controller.signal.aborted) {
          await pollTasks();
        }
      }
    })();

    return () => {
      controller.abort();
    };
  }, [selectedTask?.id, instanceId, pollTasks]);

  useEffect(() => {
    if (!selectedTask || !["Succeeded", "Failed", "Cancelled"].includes(selectedTask.status)) return;
    let cancelled = false;
    api.getTaskOutput(instanceId, selectedTask.id)
      .then((output) => { if (!cancelled) setLogText(output || ""); })
      .catch(() => { if (!cancelled) setLogText(""); });
    return () => { cancelled = true; };
  }, [instanceId, selectedTask?.id, selectedTask?.status]);

  // Scroll log to bottom on new content.
  useEffect(() => {
    if (logRef.current) {
      logRef.current.scrollTop = logRef.current.scrollHeight;
    }
  }, [logText]);

  async function handleCancel(taskId) {
    setCancellingId(taskId);
    setActionError("");
    try {
      await api.cancelTask(instanceId, taskId);
      pollTasks();
    } catch (err) {
      setActionError(err.message || "Cancel failed");
    } finally {
      setCancellingId(null);
    }
  }

  async function handlePurge(taskId) {
    setActionError("");
    try {
      await api.cancelTask(instanceId, taskId);
      if (selectedTask?.id === taskId) {
        setSelectedTask(null);
        setLogText("");
      }
      pollTasks();
    } catch (err) {
      setActionError(err.message || "Purge failed");
    }
  }

  async function handleViewOutput(taskId) {
    try {
      const output = await api.getTaskOutput(instanceId, taskId);
      setLogText(output || "");
    } catch {
      setLogText("");
    }
  }

  async function handleRunAgain(task) {
    if (onRunTask) {
      onRunTask(task);
    }
  }

  function handleSelectTask(task) {
    setSelectedTask(task);
    setLogText("");
    if (["Succeeded", "Failed", "Cancelled"].includes(task.status)) {
      api.getTaskOutput(instanceId, task.id).then((output) => setLogText(output || "")).catch(() => setLogText(""));
    }
  }

  // Separate running, queued, and history tasks.
  const runningTask = tasks.find((t) => t.status === "Running");
  const queuedTasks = tasks.filter((t) => t.status === "Queued");
  const historyTasks = tasks.filter((t) => ["Succeeded", "Failed", "Cancelled"].includes(t.status));

  if (loading) {
    return <div className="p-6 text-sm text-muted-foreground">Loading tasks…</div>;
  }

  return (
    <div className="flex h-full">
      {/* Task list sidebar */}
      <div className="w-64 border-r border-border overflow-y-auto shrink-0">
        <div className="p-3 border-b border-border">
          <Button size="sm" className="w-full" onClick={() => onRunTask(null)} disabled={!instance}>
            <Play className="h-3.5 w-3.5" /> Run task
          </Button>
          <a href={DOCS.tasksOnPersistentAgents} target="_blank" rel="noopener" className="block mt-1 text-xs text-accent hover:underline text-center">Learn more</a>
        </div>

        {/* Running task */}
        {runningTask && (
          <div className="border-b border-border">
            <div
              className={`px-3 py-2 cursor-pointer ${selectedTask?.id === runningTask.id ? "bg-muted" : ""} hover:bg-muted/50`}
              onClick={() => handleSelectTask(runningTask)}
            >
              <div className="flex items-center gap-2">
                <Loader2 className="h-3 w-3 animate-spin text-emerald-400 shrink-0" />
                <span className="text-xs font-medium truncate">{runningTask.preview || runningTask.id.slice(0, 8)}</span>
              </div>
              <div className="flex items-center justify-between mt-1">
                <span className="text-[10px] text-muted-foreground">
                  {runningTask.startedAt ? `Started ${formatShortTime(new Date(runningTask.startedAt))}` : "Running"}
                </span>
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-5 px-1.5 text-[10px] text-destructive"
                  onClick={(e) => { e.stopPropagation(); handleCancel(runningTask.id); }}
                  disabled={cancellingId === runningTask.id}
                >
                  {cancellingId === runningTask.id ? <Loader2 className="h-2.5 w-2.5 animate-spin" /> : <Square className="h-2.5 w-2.5" />}
                  Cancel
                </Button>
              </div>
              {runningTask.autoContinue && (
                <div className="mt-1 text-[10px] text-muted-foreground">
                  {formatAutoContinueSummary(runningTask.autoContinue, runningTask.status)}
                </div>
              )}
            </div>
          </div>
        )}

        {/* Queued tasks */}
        {queuedTasks.length > 0 && (
          <div className="border-b border-border">
            <div className="px-3 py-1.5 text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">
              Queued ({queuedTasks.length})
            </div>
            {queuedTasks.map((task) => (
              <div
                key={task.id}
                className={`px-3 py-2 cursor-pointer ${selectedTask?.id === task.id ? "bg-muted" : ""} hover:bg-muted/50`}
                onClick={() => handleSelectTask(task)}
              >
                <div className="flex items-center gap-2">
                  <Clock className="h-3 w-3 text-zinc-400 shrink-0" />
                  <span className="text-xs font-medium truncate">{task.preview || task.id.slice(0, 8)}</span>
                  <HandoffBadge handoff={task.handoff} />
                  {taskSourceLabel(task.requestedBy) && <span className="text-[10px] text-accent">Started by webhook</span>}
                </div>
                <div className="flex items-center justify-between mt-1">
                  <span className="text-[10px] text-muted-foreground">
                    {task.createdAt ? `Queued ${formatShortTime(new Date(task.createdAt))}` : "Queued"}
                  </span>
                  <Button
                    variant="ghost"
                    size="sm"
                    className="h-5 px-1.5 text-[10px] text-destructive"
                    onClick={(e) => { e.stopPropagation(); handleCancel(task.id); }}
                    disabled={cancellingId === task.id}
                  >
                    <XCircle className="h-2.5 w-2.5" />
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}

        {/* History */}
        {historyTasks.length > 0 && (
          <div>
            <div className="px-3 py-1.5 text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">
              History
            </div>
            {historyTasks.map((task) => {
              const statusIcon = task.status === "Succeeded"
                ? <CheckCircle className="h-3 w-3 text-teal-400 shrink-0" />
                : task.status === "Cancelled"
                  ? <Square className="h-3 w-3 text-amber-400 shrink-0" />
                  : <XCircle className="h-3 w-3 text-red-400 shrink-0" />;
              return (
                <div
                  key={task.id}
                  className={`px-3 py-2 cursor-pointer ${selectedTask?.id === task.id ? "bg-muted" : ""} hover:bg-muted/50`}
                  onClick={() => handleSelectTask(task)}
                >
                  <div className="flex items-center gap-2">
                    {statusIcon}
                  <span className="text-xs font-medium truncate">{task.preview || task.id.slice(0, 8)}</span>
                  <HandoffBadge handoff={task.handoff} />
                  {taskSourceLabel(task.requestedBy) && <span className="text-[10px] text-accent">Started by webhook</span>}
                  </div>
                  {task.continuedFrom && <button type="button" className="ml-5 block text-[10px] text-accent hover:underline" onClick={(e) => { e.stopPropagation(); const parent = tasks.find((item) => item.id === task.continuedFrom); if (parent) handleSelectTask(parent); }}>Continued from {task.continuedFrom.slice(0, 8)}</button>}
                  <div className="flex items-center justify-between mt-1">
                    <span className="text-[10px] text-muted-foreground">
                      {task.completedAt ? formatShortTime(new Date(task.completedAt)) : task.status}
                      {task.exitCode != null && ` · exit ${task.exitCode}`}
                    </span>
                    {task.autoContinue && (
                      <span className="text-[10px] text-muted-foreground">{formatAutoContinueSummary(task.autoContinue, task.status)}</span>
                    )}
                    <div className="flex items-center gap-0.5">
                      {canContinueTask(task, definition) && <Button variant="ghost" size="sm" className="h-5 px-1.5 text-[10px]" title="Continue this task" aria-label="Continue this task" onClick={(e) => { e.stopPropagation(); onRunTask(task, true); }}><GitBranch className="h-2.5 w-2.5" /></Button>}
                      <Button
                        variant="ghost"
                        size="sm"
                        className="h-5 px-1.5 text-[10px]"
                        title="Run again"
                        onClick={(e) => { e.stopPropagation(); handleRunAgain(task); }}
                      >
                        <RotateCw className="h-2.5 w-2.5" />
                      </Button>
                      <Button
                        variant="ghost"
                        size="sm"
                        className="h-5 px-1.5 text-[10px] text-destructive"
                        title="Purge"
                        onClick={(e) => { e.stopPropagation(); handlePurge(task.id); }}
                      >
                        <Trash2 className="h-2.5 w-2.5" />
                      </Button>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}

        {tasks.length === 0 && (
          <div className="p-4 text-xs text-muted-foreground text-center">
            No tasks yet. Click "Run task" to start one.
          </div>
        )}
        {actionError && (
          <div className="px-3 py-2 border-t border-border">
            <p className="text-[10px] text-destructive">{actionError}</p>
          </div>
        )}
      </div>

      {/* Task detail / log area */}
      <div className="flex-1 overflow-hidden flex flex-col">
        {selectedTask ? (
          <>
            {/* Task header */}
            <div className="flex items-center justify-between border-b border-border px-4 py-2 shrink-0">
              <div className="flex items-center gap-2 min-w-0">
                <StatusIcon task={selectedTask} />
                <span className="text-sm font-medium truncate">{selectedTask.preview || selectedTask.id.slice(0, 8)}</span>
                <span className={`inline-flex items-center rounded-full px-2 py-0.5 text-[10px] font-medium ${STATUS_STYLES[selectedTask.status] || "bg-zinc-800 text-zinc-300"}`}>
                  {selectedTask.status}
                </span>
              </div>
              <div className="flex items-center gap-2 text-xs text-muted-foreground shrink-0">
                {selectedTask.startedAt && (
                  <span>Started {formatLocalTime(new Date(selectedTask.startedAt))}</span>
                )}
                {selectedTask.startedAt && selectedTask.completedAt && (
                  <span>· {formatTaskDuration(new Date(selectedTask.startedAt), new Date(selectedTask.completedAt))}</span>
                )}
                {selectedTask.status === "Running" && selectedTask.startedAt && (
                  <span>· {formatDuration(Date.now() - new Date(selectedTask.startedAt).getTime())} elapsed</span>
                )}
                {selectedTask.continuedFrom && (
                  <button type="button" className="text-accent hover:underline" onClick={() => { const parent = tasks.find((task) => task.id === selectedTask.continuedFrom); if (parent) handleSelectTask(parent); }}>Continued from {tasks.some((task) => task.id === selectedTask.continuedFrom) ? selectedTask.continuedFrom : selectedTask.continuedFrom.slice(0, 8)}</button>
                )}
                {canContinueTask(selectedTask, definition) && (
                  <Button variant="secondary" size="sm" onClick={() => onRunTask(selectedTask, true)} className="text-xs" title="Continue this task" aria-label="Continue this task"><GitBranch className="h-3 w-3" /> Continue</Button>
                )}
                {selectedTask.exitCode != null && <span>· exit {selectedTask.exitCode}</span>}
                {selectedTask.reason && <span className="text-destructive">· {selectedTask.reason}</span>}
                {selectedTask.autoContinue && (
                  <span>· {formatAutoContinueSummary(selectedTask.autoContinue, selectedTask.status)}</span>
                )}
                {selectedTask.autoContinue && !["Running", "Queued"].includes(selectedTask.status) && stopReasonMayBeUnfinished(selectedTask.autoContinue.stopReason) && canContinueTask(selectedTask, definition) && (
                  <span className="text-amber-400">The work may be unfinished. <Button variant="link" size="sm" className="h-auto p-0 text-amber-400 text-xs" onClick={() => onRunTask(selectedTask, true)}>Continue</Button> picks it up.</span>
                )}
                {selectedTask.status === "Running" && (
                  <Button
                    variant="secondary"
                    size="sm"
                    onClick={() => handleCancel(selectedTask.id)}
                    disabled={cancellingId === selectedTask.id}
                    className="text-xs"
                  >
                    {cancellingId === selectedTask.id ? <Loader2 className="h-3 w-3 animate-spin" /> : <Square className="h-3 w-3" />}
                    Cancel
                  </Button>
                )}
                {["Succeeded", "Failed"].includes(selectedTask.status) && (
                  <Button variant="secondary" size="sm" onClick={() => handleRunAgain(selectedTask)} className="text-xs">
                    <RotateCw className="h-3 w-3" /> Run again
                  </Button>
                )}
              </div>
            </div>

            {/* Log / output area */}
            <div ref={logRef} className="flex-1 overflow-y-auto p-4 space-y-4">
              <HandoffPanel handoff={selectedHandoff} />
              <div className="font-mono text-xs leading-relaxed">
              {logLoading && selectedTask.status === "Running" && !logText && (
                <div className="flex items-center gap-2 text-muted-foreground">
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  Waiting for output…
                </div>
              )}
              {logText ? (
                <pre className="whitespace-pre-wrap break-words">{stripAnsi(logText)}</pre>
              ) : !logLoading && (
                <div className="text-muted-foreground">No output available.</div>
              )}
              </div>
            </div>
          </>
        ) : (
          <div className="flex-1 flex items-center justify-center text-sm text-muted-foreground">
            Select a task to view details
          </div>
        )}
      </div>
    </div>
  );
}

function StatusIcon({ task }) {
  switch (task.status) {
    case "Running":
      return <Loader2 className="h-4 w-4 animate-spin text-emerald-400 shrink-0" />;
    case "Queued":
      return <Clock className="h-4 w-4 text-zinc-400 shrink-0" />;
    case "Succeeded":
      return <CheckCircle className="h-4 w-4 text-teal-400 shrink-0" />;
    case "Cancelled":
      return <Square className="h-4 w-4 text-amber-400 shrink-0" />;
    case "Failed":
      return <XCircle className="h-4 w-4 text-red-400 shrink-0" />;
    default:
      return null;
  }
}
