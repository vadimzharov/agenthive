import React, { useCallback, useEffect, useRef, useState } from "react";
import { cachedDefinition } from "../lib/agentDefinitions.js";
import { ArrowLeft, ExternalLink, KeyRound, Check, ShieldAlert, Shield, TriangleAlert, Play, Pencil, RotateCw, Maximize2, Minimize2 } from "lucide-react";
import { Button } from "./ui/button";
import { PhaseBadge, HeaderPill } from "./ui/badge";
import { ConnectionsButton } from "./ConnectionsPanel";
import { cn } from "../lib/utils";
import { AgentTerminalPage } from "./AgentTerminalPage";
import { ShellPage } from "./ShellPage";
import { AgentBrowserPage } from "./AgentBrowserPage";
import { AgentIDEPage } from "./AgentIDEPage";
import { ExtensionSurfacePage } from "./ExtensionSurfacePage";
import { TaskOutputPage } from "./TaskOutputPage";
import { WorkspacePage } from "./WorkspacePage";
import { InstanceStatusPanel, stepSummary } from "./InstanceStatus";
import { hintFor } from "./statusErrors.js";
import { agentPageHelperValues, failedAgentHelperValues, failedAgentLogTails } from "../lib/helper/agentFailure.js";
import { InstanceDialog } from "./InstanceDialog";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { UpdateBadge, SkillsOutdatedBadge, ChatQuestionsChip } from "./InstanceTable";
import { openQuestionsByAgent } from "../lib/chat.js";
import { UpdateDialog } from "./UpdateDialog";
import { RerunDialog } from "./RerunDialog";
import { StopStartDialog } from "./StopStartDialog";
import { RestartDialog } from "./RestartDialog";
import { AgentSandboxPermissionSummary } from "./AgentSandboxPermissionSummary";
import { ProcessRestartDialog } from "./ProcessRestartDialog";
import { ModeIcon } from "./ui/mode-icon";
import { api } from "../lib/api";
import { effectiveOwner, ownerLabel } from "../lib/owner";
import { SURFACE_AUTH, surfaceAuthIssueLabel, surfaceUrls, extensionSurfaces } from "../lib/surfaceAuth";
import { instanceActions, instanceConditions, isRestoreOnHold } from "../lib/instanceActions";
import { hasChatTab } from "../lib/router.js";
import { shouldShowRestartAfterSave } from "../lib/agentPage.js";
import { HELPER_PLACES } from "../lib/docsLinks.js";
import { agentPageNetworkHelperValues } from "../lib/helper/context.js";
import { TasksTab } from "./TasksTab";
import { AgentChatTab } from "./chat/AgentChatTab.jsx";
import { RunTaskDialog } from "./RunTaskDialog";
import { taskChipText } from "../lib/taskHelpers";
import { HandoffBadge } from "./handoffs/HandoffPanel";
import { currentTaskHandoff } from "../lib/currentTaskHandoff";
import { childCounts, effectiveChildLimit, isFinishedChild } from "../lib/agenthiveAccess";
import { podSecurityLabel } from "../lib/podSecurityLabel.js";
import { uploadFiles } from "../lib/upload";
import { FilesPage } from "./FilesPage";
import { TagChips } from "./TagChips";
import { MetricsTab } from "./metrics/MetricsTab";
import { AgentNetworkTab } from "./agent/AgentNetworkTab";
import { ChildrenBadge, Tip, WarningBadge } from "./agent/HeaderBadges.jsx";
import { InstanceMenu } from "./InstanceMenu.jsx";
import { AskHelperControl } from "./helper/AskHelperControl.jsx";
import { DeleteInstanceDialog } from "./DeleteInstanceDialog.jsx";
import { AgentRollbackDialog } from "./AgentRollbackDialog.jsx";
import { AgentBackupDialog } from "./AgentBackupDialog.jsx";
import { focusAvailableForTab, focusChromeForTab, focusPillOpacity, readFocusMode, shouldFadeFocusPill, writeFocusMode, FOCUS_PILL_FADE_DELAY_MS } from "../lib/focusMode.js";
import { canEmbedIDE, ideSurface, shouldMountIDEFrame, shouldResetOpenedIDE } from "../lib/ideEmbedding.js";

// Single full-bleed page for an instance, with TTY, Shell and (when the
// capability is enabled) Browser as tabs of the same page (see issues
// #13/#4) rather than separate sidebar destinations -- the sidebar just
// navigates here, and `tab` (sub-state of the "agent" view) decides
// which page's content renders below the shared header.
export function AgentPage({ instance, loading, tab, onTabChange, onBack, onRefresh, user, authMode, onOpenAgent, onTagClick, onTransferOwner, onNavigate, onCreateHelper, instances = [], openChatQuestions, chatStatus, onChatChanged }) {
  const [outputControls, setOutputControls] = useState(null);
  const [helperLogLines, setHelperLogLines] = useState("");
  const [focusPreference, setFocusPreference] = useState(readFocusMode);
  const [focusPillFaded, setFocusPillFaded] = useState(false);
  const [focusPointerNear, setFocusPointerNear] = useState(false);
  const [focusPillFocused, setFocusPillFocused] = useState(false);
  const [reducedMotion, setReducedMotion] = useState(() => window.matchMedia?.("(prefers-reduced-motion: reduce)").matches || false);
  // Copy the browser sidecar's own web-UI password -- only relevant for
  // its PUBLIC URL (the embedded tab below is auto-logged-in by the
  // backend proxy; see browser.go). Same on-click-only fetch contract as
  // the instance table's "Copy password": never loaded with the page.
  const [copying, setCopying] = useState(false);
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState("");
  const [uploadState, setUploadState] = useState(null);
  const [pendingInsert, setPendingInsert] = useState("");
  const [ideReloadKey, setIdeReloadKey] = useState(0);
  const [openedIDEId, setOpenedIDEId] = useState(null);
  const [ideSession, setIDESession] = useState({ id: null, state: "idle", error: "" });
  const currentAgentIdRef = useRef(instance?.spec?.id);
  currentAgentIdRef.current = instance?.spec?.id;
  const currentIDESurface = ideSurface(instance);
  const currentIDEEmbeddable = canEmbedIDE(instance, window.location.origin, authMode);
  const currentIDEReady = Boolean(instance && instanceActions(instance).podTabsEnabled && !instance.spec.stopped && !isRestoreOnHold(instance) && instance.phase !== "BackingUp");
  const uploadAbortRef = useRef(null);
  useEffect(() => () => {
    uploadAbortRef.current?.abort();
    uploadAbortRef.current = null;
  }, []);
  const focusAvailableForRoute = focusAvailableForTab(tab);
  const focusModeActive = focusPreference && focusAvailableForRoute;
  useEffect(() => { writeFocusMode(focusPreference); }, [focusPreference]);
  useEffect(() => {
    const query = window.matchMedia?.("(prefers-reduced-motion: reduce)");
    if (!query) return;
    const update = () => setReducedMotion(query.matches);
    update();
    query.addEventListener?.("change", update);
    return () => query.removeEventListener?.("change", update);
  }, []);
  useEffect(() => {
    setFocusPillFaded(false);
    if (!focusModeActive) return;
    const startedAt = Date.now();
    const timer = window.setTimeout(() => setFocusPillFaded(shouldFadeFocusPill(Date.now() - startedAt, reducedMotion)), FOCUS_PILL_FADE_DELAY_MS);
    const pointer = (event) => setFocusPointerNear(event.clientX >= window.innerWidth - 180 && event.clientY <= 100);
    window.addEventListener("pointermove", pointer);
    return () => { window.clearTimeout(timer); window.removeEventListener("pointermove", pointer); };
  }, [focusModeActive, reducedMotion]);
  // The Status tab's "Edit & retry" and "Delete" for a failed create
  // (issue #42), same dialogs as the Agents table's.
  const [editOpen, setEditOpen] = useState(false);
  // The dialog edits a snapshot taken when it opens, like the Agents
  // table does: the live `instance` is replaced on every poll, and the
  // dialog resets its form (and jumps back to Review) whenever
  // instance.spec changes.
  const openQuestionsMap = React.useMemo(
    () => openQuestionsByAgent(openChatQuestions),
    [openChatQuestions]
  );
  const [editInstance, setEditInstance] = useState(null);
  const openEdit = () => {
    setEditInstance(instance);
    setEditOpen(true);
  };
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [resetBuildCacheOpen, setResetBuildCacheOpen] = useState(false);
  // Update confirmation (issue #240)
  const [updateOpen, setUpdateOpen] = useState(false);
  const [rerunOpen, setRerunOpen] = useState(false);
  // Restart confirmation after an edit that needs a pod restart
  const [restartTarget, setRestartTarget] = useState(null);
  const [restartFallbackReason, setRestartFallbackReason] = useState(null);
  // Process restart (#1018): restart only the agent web process
  const [processRestartTarget, setProcessRestartTarget] = useState(null);
  const [stopStartTarget, setStopStartTarget] = useState(null);
  const [stopStartAction, setStopStartAction] = useState(null);
  const [rollbackOpen, setRollbackOpen] = useState(false);
  const [rollbackMode, setRollbackMode] = useState("rollback");
  const [upgradeBackupOpen, setUpgradeBackupOpen] = useState(false);
  // Stable identity: TaskOutputPage re-publishes its header controls whenever
  // onRerun changes, and that sets state here; a new arrow function on every
  // render made that an endless render loop.
  const openRerun = useCallback(() => setRerunOpen(true), []);
  // Run task dialog (issue #406)
  const [runTaskOpen, setRunTaskOpen] = useState(false);
  const [runTaskPrefill, setRunTaskPrefill] = useState(null);
  const [repositories, setRepositories] = useState(null);
  const [accessKey, setAccessKey] = useState(null);
  const [accessKeyError, setAccessKeyError] = useState("");
  const [children, setChildren] = useState([]);
  const [metricsStatus, setMetricsStatus] = useState(null);
  const [rotateKeyOpen, setRotateKeyOpen] = useState(false);
  const accessId = instance?.spec?.id;
  const accessEnabled = !!instance?.spec?.capabilities?.["agenthive-access"];
  // Children outlive the capability being turned off and still go with the
  // parent on delete, so look them up whenever the parent has any.
  const hasChildren = (instance?.childCount ?? 0) > 0;
  useEffect(() => {
    let live = true;
    api.getMetricsStatus().then((value) => { if (live) setMetricsStatus(value); }).catch(() => { if (live) setMetricsStatus(null); });
    return () => { live = false; };
  }, []);
  useEffect(() => {
    if (!accessId || instance?.spec?.parentId) { setAccessKey(null); setChildren([]); return; }
    let live = true;
    if (accessEnabled) {
      api.getInstanceAccessKeyMetadata(accessId)
        .then((key) => { if (live) { setAccessKey(key); setAccessKeyError(""); } })
        .catch((err) => { if (live) setAccessKeyError(err.message); });
    } else {
      setAccessKey(null);
    }
    if (accessEnabled || hasChildren) {
      api.listInstances({ parent: accessId }).then((list) => { if (live) setChildren(list || []); }).catch(() => {});
    } else {
      setChildren([]);
    }
    return () => { live = false; };
  }, [accessId, accessEnabled, hasChildren, instance?.spec?.parentId]);
  // Fetch repositories for the dialog.
  useEffect(() => {
    if (!runTaskOpen) return;
    api.listRepositories().then(setRepositories).catch(() => setRepositories([]));
  }, [runTaskOpen]);
  useEffect(() => {
    if (!instance) {
      if (openedIDEId) setOpenedIDEId(null);
      if (ideSession.id) setIDESession({ id: null, state: "idle", error: "" });
      return;
    }
    const id = instance.spec.id;
    if (openedIDEId && openedIDEId !== id) setOpenedIDEId(null);
    if (ideSession.id && ideSession.id !== id) setIDESession({ id: null, state: "idle", error: "" });
    if (!currentIDEEmbeddable) {
      if (shouldResetOpenedIDE(openedIDEId, id, currentIDEEmbeddable)) setOpenedIDEId(null);
      if (ideSession.id === id && ideSession.state !== "idle") setIDESession({ id, state: "idle", error: "" });
      return;
    }
    const ready = currentIDEReady;
    if (!ready) {
      if (openedIDEId === id) setOpenedIDEId(null);
      if (ideSession.id === id && ideSession.state === "passed") setIDESession({ id, state: "idle", error: "" });
      return;
    }
    if (tab !== "ide" || !currentIDEEmbeddable || openedIDEId === id || ideSession.id === id && ideSession.state !== "idle") return;
    setIDESession({ id, state: "checking", error: "" });
    api.getMe().then(() => {
      if (currentAgentIdRef.current !== id) return;
      setIDESession({ id, state: "passed", error: "" });
      setOpenedIDEId(id);
    }).catch((err) => {
      if (currentAgentIdRef.current !== id) return;
      if (err.status === 401) window.dispatchEvent(new CustomEvent("auth-401"));
      setIDESession({ id, state: "failed", error: err.message || "Could not check the AgentHive session." });
    });
  }, [instance?.spec?.id, currentIDESurface?.url, currentIDESurface?.frameOrigin, currentIDESurface?.auth, currentIDEEmbeddable, currentIDEReady, tab, openedIDEId, ideSession]);

  if (loading) {
    return (
      <div className="max-w-5xl mx-auto px-8 py-8">
        <p className="text-sm text-muted-foreground">Loading…</p>
      </div>
    );
  }

  if (!instance) {
    return (
      <div className="max-w-5xl mx-auto px-8 py-8">
        <p className="text-sm text-destructive mb-4">This instance no longer exists.</p>
        <Button variant="secondary" onClick={onBack}>
          <ArrowLeft className="h-4 w-4" /> Back to Agents
        </Button>
      </div>
    );
  }

  const name = instance.spec.name;
  const hasBrowser = instance.spec.capabilities?.browser != null;
  const isTask = instance.spec.mode === "task";
  const isEphemeralTask = isTask && instance.spec.workspaceVolume === "ephemeral";
  const isFinishedTask = isTask && (instance.taskStatus === "Succeeded" || instance.taskStatus === "Failed");
  const isStopped = instance.spec.stopped === true;
  const backingUp = instance.phase === "BackingUp";
  const restoreOnHold = isRestoreOnHold(instance);
  const conditionStates = instanceConditions(instance);
  const actions = instanceActions(instance);
  const canEdit = authMode === "none" || user?.role === "admin" || effectiveOwner(instance.spec.owner) === effectiveOwner(user?.subject);
  const unknownDefinition = !cachedDefinition(instance.spec.agentType);
  // Ownership banner: show when admin viewing another user's instance.
  const showOwnerBanner =
    authMode !== "none" && user?.role === "admin" && effectiveOwner(instance.spec.owner) !== user.subject;
  const ownerDisplay = ownerLabel(instance.spec.owner);
  const publicUrls = surfaceUrls(instance);
  // Proxy surface tabs: one per extension surface with proxy:true.
  // Tab id is "surface:<capability>:<key>" so the handler can identify it.
  const proxySurfaces = extensionSurfaces(instance).filter((s) => s.proxy);
  const tabs = [
    ...(isTask ? [{ id: "output", label: "Output" }] : []),
    ...(isFinishedTask ? [{ id: "workspace", label: "Workspace" }] : []),
    { id: "terminal", label: "TTY", pod: true },
    { id: "shell", label: "Bash", pod: true },
    ...(!isTask && instance.spec.mode === "persistent" ? [{ id: "files", label: "Files", pod: true }] : []),
    ...(hasBrowser ? [{ id: "browser", label: "Browser", pod: true }] : []),
    ...(!isTask && instance.spec.mode === "persistent" && instance.spec.capabilities?.["code-server"] != null ? [{ id: "ide", label: "IDE", pod: true }] : []),
    ...proxySurfaces.map((s) => ({ id: `surface:${s.capability}:${s.key}`, label: s.label, pod: true })),
    ...(hasChatTab(instance) ? [{ id: "chat", label: "Chat" }] : []),
    ...(instance.spec.mode !== "task" ? [{ id: "tasks", label: "Tasks" }] : []),
    { id: "status", label: "Status" },
    ...(metricsStatus?.enabled ? [{ id: "metrics", label: "Metrics" }] : []),
    { id: "network", label: "Network" },
  ];
  let effectiveTab = tabs.some((t) => t.id === tab) ? tab : isTask ? "output" : "terminal";
  if (backingUp) {
    const t = tabs.find((t) => t.id === effectiveTab);
    if (t?.pod || effectiveTab === "terminal") effectiveTab = "status";
  }
  const activeTab = effectiveTab;
  const helperPlaceID = instance.phase === "Failed" ? "agent/failed" : "agent/page";
  const helperPageValues = agentPageHelperValues(instance, activeTab, canEdit && !restoreOnHold, restoreOnHold);
  const helperValues = instance.phase === "Failed"
    ? failedAgentHelperValues(instance, stepSummary(instance), hintFor(instance.message || ""), helperLogLines)
    : helperPageValues;
  const helperQuestions = activeTab === "network" && instance.phase !== "Failed"
    ? [...HELPER_PLACES["agent/page"].suggestedQuestions, "Why is this connection blocked?"]
    : undefined;
  const ideCanEmbed = currentIDEEmbeddable;
  const ownerWarning = effectiveOwner(instance.spec.owner) === "none:" ? "You're viewing an unowned agent" : `You're viewing ${ownerDisplay}'s agent`;
  const privilegedBuildkit = instance.spec.capabilities?.buildkit != null && instance.buildkitIsolation === "privileged";
  const chatRunning = instance.activeTask?.status === "Running" && instance.activeTask.kind === "chat";
  const focusWarningText = [
    showOwnerBanner ? ownerWarning : "",
    privilegedBuildkit ? "BuildKit runs privileged" : "",
    instance.activeTask?.status !== "Running" ? "" : chatRunning ? "Working on a Chat message" : `Task running: ${instance.activeTask.preview || "untitled"}`,
    instance.phase === "Degraded" ? instance.message || "Agent is degraded" : "",
  ].filter(Boolean).join(" · ");
  const podSecurityLevel = instance.podSecurityLevel || "restricted";
  const podSecurityReasons = instance.podSecurityReasons || [];
  const securityTone = podSecurityLevel === "privileged"
    ? "border-red-500/40 bg-red-500/10 text-red-300"
    : podSecurityLevel === "baseline"
      ? "border-amber-500/40 bg-amber-500/10 text-amber-300"
      : "border-emerald-500/40 bg-emerald-500/10 text-emerald-300";

  async function handleCopyBrowserPassword() {
    setCopyError("");
    setCopying(true);
    try {
      const pw = await api.getInstancePasswords(instance.spec.id);
      await navigator.clipboard.writeText(pw.browserPassword || "");
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch (err) {
      setCopyError(err.message);
    } finally {
      setCopying(false);
    }
  }

  function handleStopOrStart(action, inst) {
    setStopStartAction(action);
    setStopStartTarget(inst);
  }

  async function handleUploadFiles(files) {
    const controller = new AbortController();
    uploadAbortRef.current = controller;
    setUploadState({ status: "uploading", done: 0, count: files.length, file: "", fraction: 0 });
    try {
      const result = await uploadFiles(instance.spec.id, files, (progress) => {
        if (!controller.signal.aborted) setUploadState((current) => ({ ...current, done: progress.index, count: progress.count, file: progress.file.name, fraction: progress.fraction }));
      }, { signal: controller.signal });
      if (controller.signal.aborted) return [];
      setUploadState({ status: "done", paths: result.map((item) => item.path), count: result.length });
      return result;
    } catch (err) {
      if (!controller.signal.aborted) setUploadState(err.name === "AbortError" ? null : { status: "error", error: err.message });
      throw err;
    } finally {
      if (uploadAbortRef.current === controller) uploadAbortRef.current = null;
    }
  }

  // The header's right-side slot depends on the active tab: TTY offers
  // the instance's own public URL; Browser offers its public URL plus
  // the password that URL's own login page asks for (the embedded view
  // below needs neither -- the backend proxy handles both). Its width
  // changes with the tab, which is why the header is a grid (below), not
  // a justify-between flex row.
  let headerRight = null;
  if (activeTab === "output") {
    headerRight = outputControls;
  } else if (activeTab === "terminal" && instance.url) {
    const publicSurface = publicUrls.webUi.href ? "ui" : "tty";
    const publicHref = instance.url;
    headerRight = (
      <div className="flex min-w-0 items-center gap-2 text-xs text-muted-foreground">
        {publicSurface === "tty" && publicUrls.terminal.auth === "agenthive"
          ? <span className="shrink-0">Sign in with AgentHive</span>
          : <span className="shrink-0">user: {SURFACE_AUTH[publicSurface].username}</span>}
        <a
          href={publicHref}
          target="_blank"
          rel="noreferrer"
          className="flex min-w-0 items-center gap-1.5 hover:text-foreground"
          title="Open in new tab"
        >
          <span className="truncate">Open in new tab</span> <ExternalLink className="h-3 w-3 shrink-0" />
        </a>
      </div>
    );
  } else if (activeTab === "browser") {
    headerRight = (
      <div className="flex min-w-0 items-center gap-3">
        {copyError && (
          <span className="min-w-0 truncate text-xs text-destructive" title={copyError}>
            {copyError}
          </span>
        )}
        {instance.browserUrl && publicUrls.browser.auth !== "agenthive" && (
          <>
            <button
              type="button"
              onClick={handleCopyBrowserPassword}
              disabled={copying}
              title="Copy browser password. Username: admin"
              className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground disabled:opacity-50"
            >
              {copied ? <Check className="h-3 w-3 shrink-0" /> : <KeyRound className="h-3 w-3 shrink-0" />}
              <span className="truncate">{copied ? "Copied" : "Copy browser password"}</span>
            </button>
          </>
        )}
        {instance.browserUrl && (
          <div className="flex min-w-0 items-center gap-2 text-xs text-muted-foreground">
            {publicUrls.browser.auth === "agenthive"
              ? <span className="shrink-0">Sign in with AgentHive</span>
              : <span className="shrink-0">user: {SURFACE_AUTH.browser.username}</span>}
            <a
              href={instance.browserUrl}
              target="_blank"
              rel="noreferrer"
              className="flex min-w-0 items-center gap-1.5 hover:text-foreground"
              title="Open in new tab"
            >
              <span className="truncate">Open in new tab</span> <ExternalLink className="h-3 w-3 shrink-0" />
            </a>
          </div>
        )}
      </div>
    );
  } else if (activeTab === "ide") {
    const ide = ideSurface(instance);
    headerRight = (
      <div className="flex min-w-0 items-center gap-3 text-xs text-muted-foreground">
        {ide?.url && <a href={ide.url} target="_blank" rel="noreferrer" className="flex min-w-0 items-center gap-1.5 hover:text-foreground" title="Open in new tab">
          <span className="truncate">Open in new tab</span> <ExternalLink className="h-3 w-3 shrink-0" />
        </a>}
        <button type="button" onClick={() => { setIdeReloadKey((key) => key + 1); if (ideSession.state === "failed") setIDESession({ id: instance.spec.id, state: "idle", error: "" }); }} className="flex items-center gap-1 hover:text-foreground" title="Reload IDE">
          <RotateCw className="h-3 w-3" /> Reload
        </button>
      </div>
    );
  }

  return (
    <div className={cn("agent-page flex h-screen flex-col", focusModeActive && "agent-focus-mode")}>
      {/* Three columns (issue #196): the tabs sit in the auto-width middle
          column, centered, and the two equal minmax(0,1fr) side columns
          absorb whatever the left block (phase badge) and right block
          (per-tab links) need -- so neither moves the tabs. Both side
          blocks truncate their text and clip (overflow-hidden) rather
          than overflow: an overflowing header widens the page, and the
          scrollbars that brings shift the centered tabs too. The
          namespace gives way before the name. */}
      <header className="agent-header grid grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-center gap-4 border-b border-border px-6 py-3 shrink-0">
        <div className="-m-1 flex min-w-0 items-center gap-3 overflow-hidden p-1">
          <Button variant="ghost" size="sm" onClick={onBack} className="shrink-0">
            <ArrowLeft className="h-3.5 w-3.5" /> Agents
          </Button>
          <div className="min-w-[6rem] max-w-56 shrink-0 truncate">
            <span className="font-medium text-sm" title={instance.spec.namespace ? `${name} · Kubernetes namespace: ${instance.spec.namespace}` : name}>{name}</span>
            {instance.spec.template && <span className="block truncate text-[11px] text-muted-foreground">from template {instance.spec.template}</span>}
            {instance.spec.webhookId && <span className="block truncate text-[11px] text-accent">Started by webhook</span>}
          </div>
          <ModeIcon instance={instance} />
          {!instance.spec.parentId && (accessEnabled || hasChildren) && (
            <ChildrenBadge agents={children} active={childCounts(children).active} limit={effectiveChildLimit(instance)} stateOf={(child) => isFinishedChild(child) ? "Finished" : child.phase || "Unknown"} onOpenAgent={onOpenAgent} onOpenStatus={accessEnabled ? () => onTabChange("status") : null} />
          )}
          {showOwnerBanner && <WarningBadge icon={ShieldAlert} text={ownerWarning}>Owner</WarningBadge>}
          {privilegedBuildkit && <WarningBadge tone="red" icon={TriangleAlert} text="buildkitd runs privileged: anyone controlling this agent's builds can gain root on the node">Privileged BuildKit</WarningBadge>}
          {chatRunning && <WarningBadge icon={TriangleAlert} text="A message from Chat runs in a separate session in the same workspace. Changes you make at the same time can get in its way">Working on a Chat message</WarningBadge>}
          {instance.activeTask?.status === "Running" && !chatRunning && <WarningBadge icon={TriangleAlert} text={`Task running: ${instance.activeTask.preview || "untitled"} — typing in TTY can interfere with the task`}>Task running</WarningBadge>}
          {isEphemeralTask && <HeaderPill className="border-sky-500/40 bg-sky-500/10 text-sky-300" title="Temporary workspace (an emptyDir, deleted with the task pod)">temporary · {instance.spec.storageWorkspaceSize || "10Gi"}</HeaderPill>}
          <PhaseBadge phase={restoreOnHold ? "OnHold" : instance.phase} title={[instance.message, conditionStates.restoreOnHold?.message || conditionStates.restoreOnHold?.reason, conditionStates.settingsOutOfDate?.message || conditionStates.settingsOutOfDate?.reason, stepSummary(instance)].filter(Boolean).join("\n")} />
          {isTask && instance.taskStatus && instance.taskStatus !== "Running" && currentTaskHandoff(instance) && <HandoffBadge handoff={currentTaskHandoff(instance)} />}
          {conditionStates.settingsOutOfDate && <HeaderPill className="border-amber-500/40 bg-amber-500/10 text-amber-300" title={conditionStates.settingsOutOfDate.message || conditionStates.settingsOutOfDate.reason}>Settings may be out of date</HeaderPill>}
          {!instance.spec?.toolboxDisabled && instance.spec?.capabilities?.toolbox && <HeaderPill title={instance.spec.followedToolboxImageId ? "Following its Harness catalog image" : "Pinned to this toolbox version"}>{instance.spec.followedToolboxImageId ? "Toolbox: following" : "Toolbox: pinned"}</HeaderPill>}
          {conditionStates.restoreOnHold && <HeaderPill className="border-amber-500/40 bg-amber-500/10 text-amber-300" title={conditionStates.restoreOnHold.message || conditionStates.restoreOnHold.reason}>On hold</HeaderPill>}
          <HeaderPill className={cn("items-center gap-1", securityTone)} title={podSecurityReasons.length > 0 ? podSecurityReasons.join("; ") : `Pod Security Standard: ${podSecurityLevel}`}>
            <Shield className="h-3 w-3" />
            {podSecurityLabel(podSecurityLevel)}
          </HeaderPill>
        </div>

        <div className="agent-tabs flex items-center rounded-md bg-muted p-0.5">
          {tabs.map(({ id, label, pod }) => {
            const isPodTab = pod || (backingUp && id === "terminal");
            const disabled = (isPodTab && isFinishedTask) || (isPodTab && !actions.podTabsEnabled);
            const unavailableReason = instance.phase === "BackingUp"
              ? "Backing up: the agent is stopped until the download ends"
              : instance.phase === "Restoring"
                ? "Restoring: pod tools are unavailable while volumes are restored"
                : "Agent is stopped; start it to use the terminal";
            const title = isPodTab && !actions.podTabsEnabled ? unavailableReason : (isPodTab && isFinishedTask ? "Task finished: no running pod" : undefined);
            return (
              <span key={id} className="relative" tabIndex={disabled ? 0 : undefined} title={title}>
                <button
                  type="button"
                  onClick={() => onTabChange(id)}
                  disabled={disabled}
                  aria-disabled={disabled ? "true" : undefined}
                  className={cn(
                    "rounded-[5px] px-3 py-1 text-xs font-medium transition-colors",
                    activeTab === id ? "bg-background text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground",
                    disabled && "cursor-not-allowed opacity-50"
                  )}
                >
                  {label}
                </button>
              </span>
            );
          })}
        </div>

        <div className="-m-1 flex min-w-0 justify-end overflow-hidden p-1">
          <div className="flex items-center gap-1.5 md:gap-3">
            <ConnectionsButton inst={instance} labelClassName="agent-connections-label" />
            {(isStopped || instance.phase === "NotDeployed") && canEdit && !restoreOnHold && !backingUp && (
              <Button variant="secondary" size="sm" onClick={() => handleStopOrStart("start", instance)}>
                <Play className="h-3.5 w-3.5" /> {instance.phase === "NotDeployed" && isTask ? "Run task again" : "Start agent"}
              </Button>
            )}
            {!focusModeActive && <AskHelperControl compact isAdmin={authMode === "none" || user?.role === "admin"} onCreateHelper={onCreateHelper} placeID={helperPlaceID} conversationKey={`${helperPlaceID}-${instance.spec.id}`} values={helperValues} suggestedQuestions={helperQuestions} onLoadContext={helperPlaceID === "agent/page" ? async () => agentPageNetworkHelperValues(await api.getInstanceNetwork(instance.spec.id)) : undefined} onOptionalToggle={async (key, enabled) => {
              if (key !== "logs") return;
              if (!enabled) { setHelperLogLines(""); return; }
              try {
                const details = await api.getInstanceDetails(instance.spec.id);
                const lines = failedAgentLogTails(details);
                if (!lines) throw Object.assign(new Error("no log lines"), { userMessage: "This agent has no log lines yet." });
                setHelperLogLines(lines);
              } catch (error) { setHelperLogLines(""); throw error; }
            }} />}
            {canEdit && !restoreOnHold && (
              <Button variant="ghost" size="sm" onClick={openEdit} title="Edit" aria-label="Edit">
                <Pencil className="h-3.5 w-3.5" /> <span className="hidden md:inline">Edit</span>
              </Button>
            )}
            {!restoreOnHold && actions.processRestartEnabled && (
              <Button variant="ghost" size="sm" onClick={() => setProcessRestartTarget(instance)} title="Restart agent process" aria-label="Restart agent">
                <RotateCw className="h-3.5 w-3.5" /> <span className="hidden md:inline">Restart agent</span>
              </Button>
            )}
            {!restoreOnHold && instance.updateAvailable && (
              <UpdateBadge
                updateAvailable={instance.updateAvailable}
                onUpdate={() => setUpdateOpen(true)}
                inst={instance}
              />
            )}
            {!restoreOnHold && instance.skillsOutdated && instance.skillsOutdated.length > 0 && (
              <SkillsOutdatedBadge outdated={instance.skillsOutdated} onSkillsOutdated={() => setUpdateOpen(true)} />
            )}
            {instance.spec.mode !== "task" && openQuestionsMap?.get(instance.spec.id) > 0 && (
              <ChatQuestionsChip count={openQuestionsMap.get(instance.spec.id)} agentId={instance.spec.id} onNavigate={onNavigate} />
            )}
            {focusAvailableForRoute && <Button variant="ghost" size="sm" aria-label="Enter focus mode" title="Enter focus mode" onClick={() => setFocusPreference(true)}><Maximize2 className="h-3.5 w-3.5" /><span className="sr-only">Focus</span></Button>}
            {headerRight}
            <InstanceMenu
              instance={instance}
              onNavigate={onNavigate}
              canEdit={canEdit && !restoreOnHold}
              showOwners={!restoreOnHold && user?.role === "admin" && authMode !== "none"}
              includeStartStop
              user={user}
              authMode={authMode}
              onRunTask={() => { setRunTaskPrefill(null); setRunTaskOpen(true); }}
              onDelete={() => setDeleteOpen(true)}
              onTransferOwner={onTransferOwner}
              onStopOrStart={handleStopOrStart}
              onRestartAgent={() => onRefresh?.()}
              onRestoreFromBackup={() => { setRollbackMode("rollback"); setRollbackOpen(true); }}
              onResetBuildCache={canEdit && !restoreOnHold ? () => setResetBuildCacheOpen(true) : null}
            />
          </div>
        </div>
       </header>
      {instance.surfaceAuthIssues?.length > 0 && <div className="mx-4 mt-2 rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-200">
        {instance.surfaceAuthIssues.map((issue) => <p key={`${issue.capability}.${issue.key}`}>{surfaceAuthIssueLabel(issue, instance)}: {issue.reason}</p>)}
      </div>}
      {(activeTab === "shell" || activeTab === "terminal") && uploadState && (
        <div className={cn("agent-upload-notice flex shrink-0 items-center gap-3 border-b border-border px-6 py-2 text-xs", uploadState.status === "error" ? "bg-red-500/10 text-red-300" : "bg-emerald-500/10 text-emerald-300")}>
          <span className="min-w-0 flex-1 truncate">
            {uploadState.status === "uploading" ? `Uploading ${uploadState.file || "files"} (${uploadState.done + 1}/${uploadState.count})… ${Math.round(uploadState.fraction * 100)}%` : uploadState.status === "done" ? `Uploaded ${uploadState.count} file${uploadState.count === 1 ? "" : "s"} to the agent's Data volume` : uploadState.error}
          </span>
          {uploadState.status === "done" && uploadState.paths?.length > 0 && <button type="button" className="underline" onClick={() => navigator.clipboard?.writeText(uploadState.paths.join(" "))}>Copy paths</button>}
          {uploadState.status === "uploading" && <button type="button" className="underline" onClick={() => uploadAbortRef.current?.abort()}>Cancel</button>}
          {uploadState.status === "error" && uploadState.error.includes("Update the agent") && <Button size="sm" variant="secondary" onClick={() => setUpdateOpen(true)}>Update agent…</Button>}
          {uploadState.status !== "uploading" && <button type="button" className="underline" onClick={() => setUploadState(null)}>Dismiss</button>}
        </div>
      )}

      <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
        {activeTab === "output" && isTask && <TaskOutputPage instance={instance} onRefresh={onRefresh} onControlsChange={setOutputControls} onRerun={isFinishedTask && canEdit ? openRerun : null} />}
        {activeTab === "workspace" && isFinishedTask && <WorkspacePage instance={instance} />}
        {activeTab === "status" && (
          <InstanceStatusPanel instance={instance} onEdit={canEdit && !restoreOnHold ? openEdit : null} editDisabledReason={unknownDefinition ? `agent definition '${instance.spec.agentType}' is missing/invalid` : "You do not have permission to edit this agent"} onDelete={() => setDeleteOpen(true)} onProtectionChange={canEdit && !restoreOnHold ? async (enabled) => { await api.setDeletionProtection(instance.spec.id, enabled); onRefresh?.(); } : null} onStopOrStart={canEdit && !restoreOnHold ? handleStopOrStart : null} onResetBuildCache={canEdit && !restoreOnHold ? () => setResetBuildCacheOpen(true) : null} showBackupProgress={backingUp}>
            {(instance.spec.namespace || instance.spec.tags?.length > 0) && <div className="space-y-2 text-xs text-muted-foreground">
              {instance.spec.namespace && <p className="break-all">Kubernetes namespace: <span className="font-mono">{instance.spec.namespace}</span></p>}
              {instance.spec.tags?.length > 0 && <div className="flex flex-wrap items-center gap-2"><span>Tags</span><TagChips instance={instance} onTagClick={onTagClick} /></div>}
            </div>}
            {accessEnabled && !instance.spec.parentId && !restoreOnHold && (
              <section className="rounded-lg border border-border p-3 text-sm">
                <div className="flex flex-wrap items-center gap-3">
                  <span className="font-medium">AgentHive access</span>
                  {accessKey && <span className="text-muted-foreground">Issued {new Date(accessKey.createdAt).toLocaleString()}{accessKey.lastUsed ? ` · last used ${new Date(accessKey.lastUsed).toLocaleString()}` : ""}</span>}
                  {accessKeyError && <span className="text-muted-foreground">Key status unavailable: {accessKeyError}</span>}
                  {canEdit && <Button size="sm" variant="secondary" onClick={() => setRotateKeyOpen(true)}>Rotate key</Button>}
                  <span className="text-muted-foreground">Active children: {childCounts(children).active} of {effectiveChildLimit(instance)}{childCounts(children).active >= effectiveChildLimit(instance) && <span className="ml-1 text-amber-400">Limit reached; the server will reject another child.</span>}</span>
                </div>
                {children.length > 0 && <ul className="mt-2 flex flex-wrap gap-x-4 gap-y-1">{children.map((child) => <li key={child.spec.id}><button className="text-accent hover:underline" onClick={() => onOpenAgent?.(child)}>{child.spec.name}</button><span className="ml-1 text-xs text-muted-foreground">{isFinishedChild(child) ? "Finished" : child.phase || "Unknown"}</span></li>)}</ul>}
              </section>
            )}
            <AgentSandboxPermissionSummary capabilities={instance.spec.capabilities} />
          </InstanceStatusPanel>
        )}
        {activeTab === "metrics" && metricsStatus?.enabled && <MetricsTab instance={instance} status={metricsStatus} />}
        {activeTab === "network" && <AgentNetworkTab instance={instance} onEdit={canEdit && !restoreOnHold ? openEdit : null} onRestart={canEdit && !restoreOnHold ? () => setRestartTarget(instance) : null} onRefresh={onRefresh} />}
        {activeTab === "chat" && (
          <div className="flex h-full shrink-0 flex-col">
            <AgentChatTab instance={instance} instances={instances} user={user} authMode={authMode} status={chatStatus} onChanged={onChatChanged} onNavigate={onNavigate} />
          </div>
        )}
        {!restoreOnHold && activeTab === "tasks" && instance.spec.mode !== "task" && (
          <TasksTab
            instance={instance}
            definition={cachedDefinition(instance.spec.agentType)}
            onRunTask={(task, continueTask = false) => { setRunTaskPrefill(task ? { ...task, continueTask } : null); setRunTaskOpen(true); }}
            onRefresh={onRefresh}
          />
        )}
      {focusModeActive && focusChromeForTab(activeTab) === "bar" && (
        <div className="flex h-7 shrink-0 items-center justify-between border-b border-border bg-card px-3 text-xs">
          <span className="flex min-w-0 items-center gap-2">
            <span className="truncate font-medium">{name}</span>
            {focusWarningText && <Tip text={focusWarningText}><span className="h-2 w-2 shrink-0 rounded-full bg-amber-400" /></Tip>}
          </span>
          <button type="button" aria-label="Exit focus mode" onClick={() => setFocusPreference(false)} className="rounded px-2 py-0.5 font-semibold hover:bg-muted">Exit <Minimize2 className="ml-1 inline h-3 w-3" /></button>
        </div>
      )}
        <div className="min-h-0 flex-1">
          {(isStopped || restoreOnHold) && activeTab !== "output" && activeTab !== "status" && !backingUp && (
            <div className="flex h-full items-center justify-center">
              <div className="max-w-md text-center px-6">
                <p className="text-base text-muted-foreground mb-4">{restoreOnHold ? "This agent is on hold while the restore issue is resolved." : "This agent is shut down. Its workspace, config and credentials are kept."}</p>
                {canEdit && instance.phase !== "NotDeployed" && !restoreOnHold && (
                  <Button variant="secondary" size="sm" onClick={() => handleStopOrStart("start", instance)}>
                <Play className="h-3.5 w-3.5" /> {instance.phase === "NotDeployed" && isTask ? "Run task again" : "Start agent"}
                  </Button>
                )}
              </div>
            </div>
          )}
          {!isStopped && !restoreOnHold && activeTab === "terminal" && <AgentTerminalPage instance={instance} onUploadFiles={handleUploadFiles} pendingInsert={pendingInsert} onInsertSent={() => setPendingInsert("")} />}
          {!isStopped && !restoreOnHold && activeTab === "shell" && <ShellPage instance={instance} onUploadFiles={handleUploadFiles} pendingInsert={pendingInsert} onInsertSent={() => setPendingInsert("")} />}
          {!isStopped && !restoreOnHold && activeTab === "files" && <FilesPage instance={instance} onInsert={(value) => { setPendingInsert(value); const hasTTY = cachedDefinition(instance.spec.agentType)?.interactive?.terminal || instance.spec.capabilities?.terminal != null; onTabChange(hasTTY ? "terminal" : "shell"); }} />}
          {!isStopped && !restoreOnHold && activeTab === "browser" && <AgentBrowserPage instance={instance} />}
          {!isStopped && !restoreOnHold && !backingUp && actions.podTabsEnabled && (activeTab === "ide" || shouldMountIDEFrame(openedIDEId, instance.spec.id, ideCanEmbed, true, ideSession.id === instance.spec.id && ideSession.state === "passed")) && (
            <AgentIDEPage instance={instance} reloadKey={ideReloadKey} active={activeTab === "ide"} frameEnabled={shouldMountIDEFrame(openedIDEId, instance.spec.id, ideCanEmbed, true, ideSession.id === instance.spec.id && ideSession.state === "passed")} authMode={authMode} sessionError={ideSession.state === "failed" ? ideSession.error : ""} onEdit={canEdit ? openEdit : null} onRetry={() => { setOpenedIDEId(null); setIDESession({ id: instance.spec.id, state: "idle", error: "" }); }} />
          )}
          {proxySurfaces.map((s) => (
            !isStopped && !restoreOnHold && activeTab === `surface:${s.capability}:${s.key}` && <ExtensionSurfacePage key={s.capability + s.key} instance={instance} surface={s} />
          ))}
        </div>
      </div>

      {focusModeActive && focusChromeForTab(activeTab) === "pill" && <div className="agent-focus-pill" style={{ "--pill-opacity": focusPillOpacity(focusPillFaded, focusPointerNear, focusPillFocused) }} onFocus={() => setFocusPillFocused(true)} onBlur={() => setFocusPillFocused(false)}>
        <span className="agent-focus-pill-part max-w-40 truncate text-xs font-medium">{name}</span>
        {focusWarningText && <Tip text={focusWarningText}><span className="h-2 w-2 rounded-full bg-amber-400" /></Tip>}
        <button type="button" aria-label="Exit focus mode" onClick={() => setFocusPreference(false)} className="agent-focus-pill-part rounded px-2 py-1 text-xs font-semibold hover:bg-muted">Exit <Minimize2 className="ml-1 inline h-3 w-3" /></button>
      </div>}
      <InstanceDialog
        open={editOpen}
        onOpenChange={setEditOpen}
        instance={editInstance || instance}
        onSaved={(updated) => {
          setEditOpen(false);
          if (shouldShowRestartAfterSave(updated)) {
            setRestartTarget(updated);
          }
          onRefresh?.();
        }}
        onApplyingInBackground={() => onRefresh?.()}
        user={user}
        onNavigate={onNavigate}
      />
      <ConfirmDialog
        open={rotateKeyOpen}
        onOpenChange={setRotateKeyOpen}
        title="Rotate AgentHive access key?"
        description="The current key will stop working. The replacement key is written directly to the agent and will never be shown here."
        confirmLabel="Rotate key"
        destructive={false}
        onConfirm={async () => { await api.rotateInstanceAccessKey(instance.spec.id); setAccessKey(await api.getInstanceAccessKeyMetadata(instance.spec.id)); onRefresh?.(); }}
      />
      <DeleteInstanceDialog instance={instance} open={deleteOpen} onOpenChange={setDeleteOpen} onDeleted={async () => { onRefresh?.(); onBack(); }} chatStatus={chatStatus} />

      {/* Update confirmation dialog (issue #240) */}
      <UpdateDialog
        open={updateOpen}
        onOpenChange={setUpdateOpen}
        instance={instance}
        onUpdated={() => onRefresh?.()}
        onBackUp={() => setUpgradeBackupOpen(true)}
      />
      <RerunDialog
        instance={instance}
        open={rerunOpen}
        onOpenChange={setRerunOpen}
        onRerun={() => onRefresh?.()}
      />
      <StopStartDialog
        open={!!stopStartTarget}
        onOpenChange={(v) => !v && setStopStartTarget(null)}
        instance={stopStartTarget}
        action={stopStartAction}
        onNavigate={onNavigate}
        onBackUp={() => setUpgradeBackupOpen(true)}
        onFillFromBackup={() => { setStopStartTarget(null); setRollbackMode("fill"); setRollbackOpen(true); }}
        onDone={() => { setStopStartTarget(null); onRefresh?.(); }}
      />
      <AgentBackupDialog instance={instance} open={upgradeBackupOpen} onOpenChange={setUpgradeBackupOpen} />
      <AgentRollbackDialog
        instance={instance}
        mode={rollbackMode}
        open={rollbackOpen}
        onOpenChange={setRollbackOpen}
        onDone={() => { setRollbackOpen(false); onRefresh?.(); }}
      />
      <RunTaskDialog
        open={runTaskOpen}
        onOpenChange={setRunTaskOpen}
        instance={instance}
        onTaskStarted={() => { setRunTaskOpen(false); setRunTaskPrefill(null); onRefresh?.(); }}
        repositories={repositories}
        prefillTask={runTaskPrefill}
        definition={cachedDefinition(instance.spec.agentType)}
      />
      <RestartDialog
        instance={restartTarget}
        onOpenChange={(v) => { !v && setRestartTarget(null); setRestartFallbackReason(null); }}
        onRestarted={() => { setRestartTarget(null); setRestartFallbackReason(null); onRefresh?.(); }}
        fallbackReason={restartFallbackReason}
        onBackUp={() => setUpgradeBackupOpen(true)}
      />
      <ProcessRestartDialog
        instance={processRestartTarget}
        onOpenChange={(v) => !v && setProcessRestartTarget(null)}
        onRestarted={() => { setProcessRestartTarget(null); onRefresh?.(); }}
        onFallbackRestart={(inst, reason) => { setProcessRestartTarget(null); setRestartFallbackReason(reason); setRestartTarget(inst); }}
      />
      <ConfirmDialog
        open={resetBuildCacheOpen}
        onOpenChange={setResetBuildCacheOpen}
        title="Reset build cache?"
        description="This empties the build cache. Running builds fail while buildkitd stops. The agent pod and its terminal session stay running. If the storage volume uses Retain, its persistent volume is left Released for an administrator to recover or clean up."
        confirmLabel="Reset build cache"
        onConfirm={async () => { await api.resetBuildCache(instance.spec.id); onRefresh?.(); }}
      />
    </div>
  );
}
