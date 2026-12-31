import React, { useCallback, useEffect, useRef, useState } from "react";
import { loadAgentDefinitions } from "./lib/agentDefinitions.js";
import { Sidebar, MobileDrawer, MobileHeader } from "./components/Sidebar";
import { RestoreBanner } from "./components/BackupRestore";
import { RestoreWaiting } from "./components/RestoreWaiting";
import { AgentsPage } from "./components/AgentsPage";
import { AgentPage } from "./components/AgentPage";
import { SettingsPage } from "./components/SettingsPage";
import { NetworkPage } from "./components/NetworkPage";
import { CredentialsPage } from "./components/CredentialsPage";
import { APIKeysPage } from "./components/APIKeysPage";
import { SavedConfigsPage } from "./components/SavedConfigsPage";
import { ConfigFilesPage } from "./components/ConfigFilesPage";
import { RepositoriesPage } from "./components/RepositoriesPage";
import { HarnessPage } from "./components/HarnessPage";
import { ImagesPage } from "./components/images/ImagesPage";
import { TemplatesPage } from "./components/templates/TemplatesPage";
import { ChatPage } from "./components/ChatPage";
import { TeamsPage } from "./components/teams/TeamsPage";
import { WebhooksPage } from "./components/WebhooksPage";
import { WebhookForm } from "./components/WebhookForm";
import { LoginPage } from "./components/LoginPage";
import { OIDCLoginPage } from "./components/OIDCLoginPage";
import { Button } from "./components/ui/button";
import { api } from "./lib/api";
import { useInstancesPoll } from "./hooks/useInstancesPoll";
import { parseLocation, pathForView, resolveTab, createRouter, buildAvailableTabs } from "./lib/router";
import { postLoginView } from "./lib/postLoginView.js";
import { logoutRedirect, signInOptions, surfaceAuthReturnPath } from "./lib/signIn.js";
import { readSidebarCollapsed, writeSidebarCollapsed } from "./lib/sidebarPreference";

// Instance list lives here, not inside AgentsPage, now that two things
// need it in sync: the sidebar's per-instance nav rows and the Agents
// table -- a create/delete anywhere has to be reflected in both without
// a second, possibly-stale fetch.
export default function App() {
  const [sidebarCollapsed, setSidebarCollapsed] = useState(readSidebarCollapsed);
  const toggleSidebar = useCallback(() => {
    setSidebarCollapsed((collapsed) => {
      const next = !collapsed;
      writeSidebarCollapsed(next);
      return next;
    });
  }, []);
  // Parse initial view from the URL (issue #252).
  const [view, setView] = useState(() => {
    const parsed = parseLocation(window.location);
    if (parsed) return parsed;
    // Unknown path → /agents (canonical redirect happens in the effect below).
    return { type: "agents" };
  });
  /* instancesLoadedRef must be declared before setInstances which
   * references it (TDZ fix, issue #252). */
  const instancesLoadedRef = useRef(false);
  const [instances, _setInstances] = useState([]);
  const setInstances = useCallback((list) => {
    _setInstances(list);
    instancesLoadedRef.current = true;
  }, []);
  const [instancesLoading, setInstancesLoading] = useState(true);
  const [instancesError, setInstancesError] = useState("");
  const [createError, setCreateError] = useState("");
  const [helperTemplateToOpen, setHelperTemplateToOpen] = useState(null);
  const [chatStatus, setChatStatus] = useState(null); // GET /api/chat
  const [openChatQuestions, setOpenChatQuestions] = useState([]);
  // Set by a page with something to lose on leaving (ConfigFilesPage's
  // open "Access files" session): returns false to cancel navigation.
  const [leaveGuard, setLeaveGuard] = useState(null);

  // Auth state (issue #224)
  const [user, setUser] = useState(null); // { name, email, role, mode } or null
  const [loginError, setLoginError] = useState("");
  const [permissionError, setPermissionError] = useState("");
  const [agentNotFound, setAgentNotFound] = useState("");
  // Set by any 401 (on mount or from a poll). What to show for it is
  // decided at render time from authMode: a 401 can arrive before
  // GET /api/auth/config has answered, and deciding in the handler then
  // showed "Session expired" instead of the local login form (and kept
  // showing it after every reload).
  const [sessionExpired, setSessionExpired] = useState(false);
  // auth.mode from the public GET /api/auth/config, known before login, so
  // a 401 shows the local login form only in "local" mode (issue #225).
  const [authMode, setAuthMode] = useState(null);
  const [oidcDisplayName, setOidcDisplayName] = useState("");
  const [localEnabled, setLocalEnabled] = useState(false);
  const [oidcErrorCode] = useState(() => new URLSearchParams(window.location.search).get("signin_error") || "");
  const routerRef = useRef(null);
  const viewRef = useRef(view);
  const leaveGuardRef = useRef(null);
  const refreshInstancesRef = useRef(null);
  viewRef.current = view;
  leaveGuardRef.current = leaveGuard;

  const navigate = useCallback((next, { force = false, replace = false } = {}) => {
    if (!force) {
      const guard = leaveGuardRef.current;
      if (guard && !guard()) return;
    }
    setPermissionError("");
    setAgentNotFound("");
    const router = routerRef.current;
    if (router) router.navigate(next, { force: true, replace });
    else setView(next);
  }, []);
  const openHelperTemplate = useCallback(async () => {
    try {
      const templates = await api.listTemplates();
      const template = (templates || []).find((item) => item.builtIn && item.name === "AgentHive helper");
      if (!template) { setCreateError("The built-in AgentHive helper template is unavailable."); return; }
      setHelperTemplateToOpen(template);
      navigate({ type: "agents" }, { force: true });
    } catch (error) { setCreateError(error.message || "Could not load the AgentHive helper template."); }
  }, [navigate]);

  // Check auth on mount (issues #224, #225).
  useEffect(() => {
    loadAgentDefinitions().catch(() => {});
  }, []);

  useEffect(() => {
    api.getAuthConfig()
      .then((c) => {
        setAuthMode(c.mode);
        setOidcDisplayName(c.oidcDisplayName || "");
        setLocalEnabled(c.localEnabled === true);
      })
      // Unknown mode: fall back to the "Session expired" prompt, not a blank page.
      .catch(() => setAuthMode(""))
      .then(() => api.getMe())
      .then((me) => {
        setUser({ name: me.name, email: me.email, role: me.role, mode: me.mode, subject: me.subject });
        // Already authenticated user on /login → redirect to /agents (issue #729).
        const router = routerRef.current;
        if (router && viewRef.current?.type === "login") {
          const redirect = router.getLoginRedirect();
          if (redirect?.startsWith("/api/surface-auth/start?")) {
            window.location.assign(redirect);
            return;
          }
          const target = postLoginView(redirect, null);
          router.navigate(target, { force: true, replace: true });
        }
      })
      .catch((err) => {
        if (err.status === 401) {
          // Save current URL for after login (issue #252).
          // Router may not be ready on first mount, so also store on window.
          const router = routerRef.current;
          if (router) router.setLoginRedirect();
          setSessionExpired(true);
        }
      });
  }, []);

  // Listen for 401/403 from the instances poll (issue #224).
  useEffect(() => {
    const handle401 = () => {
      setUser(null);
      setPermissionError("");
      // Save current URL so after re-login the user returns here (issue #252).
      const router = routerRef.current;
      if (router) router.setLoginRedirect();
      setSessionExpired(true);
    };
    const handle403 = () => {
      // The server's 403 body is just "forbidden"; show what it means here.
      setPermissionError("You don't have permission to view this resource.");
      navigate({ type: "agents" }, { replace: true });
    };
    window.addEventListener("auth-401", handle401);
    window.addEventListener("auth-403", handle403);
    return () => {
      window.removeEventListener("auth-401", handle401);
      window.removeEventListener("auth-403", handle403);
    };
  }, []);

  // One poll of the chat status for the sidebar's number and the Chat page:
  // every 15 seconds while the browser tab is visible, and after an answer.
  const signedIn = !!user;
  const refreshChatStatus = useCallback(async () => {
    try {
      const status = await api.getChatStatus();
      setChatStatus(status);
      // The marks on the agents: one request for all, only if there's a question.
      const open = status.available && status.openQuestions > 0 ? await api.getChatQuestions({ status: "open", limit: 200 }) : null;
      setOpenChatQuestions(open?.questions || []);
    } catch {
      // Keep the last state; AgentHive itself is unreachable.
    }
  }, []);
  useEffect(() => {
    if (!signedIn) return undefined;
    const poll = () => { if (document.visibilityState === "visible") refreshChatStatus(); };
    poll();
    const timer = setInterval(poll, 15000);
    document.addEventListener("visibilitychange", poll);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", poll);
    };
  }, [signedIn, refreshChatStatus]);

  const handleLogin = useCallback(async (username, password) => {
    setLoginError("");
    try {
      await api.login(username, password);
      const me = await api.getMe();
      setUser({ name: me.name, email: me.email, role: me.role, mode: me.mode, subject: me.subject });
      setPermissionError("");
      setSessionExpired(false);
      sessionStorage.removeItem("restoreWaiting");
      // Refresh instances after login so the agent-ID check has data (issue #252).
      refreshInstancesRef.current?.();
      // Navigate to the saved destination or /agents, replacing /login in history (issue #729).
      const router = routerRef.current;
      if (router) {
        const redirect = router.getLoginRedirect();
        if (redirect?.startsWith("/api/surface-auth/start?")) {
          window.location.assign(redirect);
          return;
        }
        const target = postLoginView(redirect, null);
        router.navigate(target, { force: true, replace: true });
        return;
      }
      setView({ type: "agents" });
    } catch (err) {
      setLoginError(err.message);
    }
  }, []);

  // Router integration (issue #252).
  // Initialize router and wire popstate on mount.
  useEffect(() => {
    const router = createRouter({
      setView: (next) => {
        setView(next);
        viewRef.current = next;
      },
      getLeaveGuard: () => leaveGuardRef.current,
      getCurrentView: () => viewRef.current,
      pathForViewFn: pathForView,
    });
    routerRef.current = router;

    // Canonical redirect: / and unknown paths → /agents (replaceState, no
    // extra history entry).
    if (window.location.pathname === "/" || !parseLocation(window.location)) {
      history.replaceState({ view: { type: "agents" } }, "", "/agents");
      setView({ type: "agents" });
      viewRef.current = { type: "agents" };
    } else {
      // Store the initial URL as the login redirect target, so if auth
      // fails we show login and then restore this path after success.
      const requestedReturn = surfaceAuthReturnPath(window.location);
      if (requestedReturn) router.setLoginRedirect(requestedReturn);
      else if (window.location.pathname !== "/login") router.setLoginRedirect();
    }

    window.addEventListener("popstate", router.onPopState);
    return () => window.removeEventListener("popstate", router.onPopState);
  }, []);

  // leaveGuard needs to be accessible from the router (which is created
  // in the mount effect and doesn't re-run when leaveGuard changes).
  const handleLogout = useCallback(async () => {
    const result = await api.logout();
    setUser(null);
    setPermissionError("");
    const redirect = logoutRedirect(result);
    if (redirect) {
      window.location.assign(redirect);
      return;
    }
    navigate({ type: "login" }, { replace: true });
  }, [navigate]);

  // Busy = any instance mid-change (not taskStatus "Running" — tasks
  // run for 30-60+ minutes; the 5 s idle poll catches completion).
  const getBusy = useCallback(
    (insts) =>
      insts.some(
        (i) =>
          ["Provisioning", "Updating", "Deleting"].includes(i.phase) ||
          (i.steps || []).some((s) => s.state === "Running") ||
          !!i.restarting
      ),
    []
  );

  // Unified background poll: 5 s idle, 2 s busy. Replaces the old busy
  // loop (App.jsx) and the AgentsPage restart interval. Exposes `refresh`
  // for manual calls (create, delete, save, SSE done, etc.) which
  // coalesce with the automatic poll via an in-flight guard and trailing
  // refresh. Pauses when the tab is hidden.
  const refreshInstances = useInstancesPoll(
    setInstances,
    setInstancesError,
    setInstancesLoading,
    getBusy
  );
  // Ref so handleLogin (declared before refreshInstances) can call it
  // without a TDZ error (issue #252).
  refreshInstancesRef.current = refreshInstances;

  // The dialog closes once the fast pre-flight passes (InstanceDialog's
  // handleSubmit); Create then returns 202 as soon as the record is
  // written (issue #147), so the real instance is listed right away as
  // Provisioning -- no placeholder row. Its failure, if any, shows up as
  // the instance going Failed and in this banner.
  const handleCreate = useCallback(
    (payload) => {
      setCreateError("");
      api
        .createInstance(payload)
        .then((accepted) => {
          refreshInstances();
          return api.waitForRequest(accepted.spec.id, accepted.requestId);
        })
        .catch((err) => setCreateError(`Failed to create "${payload.name}": ${err.message}`))
        .finally(refreshInstances);
    },
    [refreshInstances]
  );

  const handleTransferOwner = useCallback(
    async (id, owner) => {
      await api.transferOwner(id, owner);
      refreshInstances();
    },
    [refreshInstances]
  );

  // Owners exist only when users do: auth.mode none makes everyone admin and
  // every instance unowned, so the Owner column and "Change owner" are noise there.
  const showOwners = user?.role === "admin" && !!authMode && authMode !== "none";

  const isAdmin = user?.role === "admin";

  // Validate route permissions and agent IDs after auth + instances load
  // (issue #252). Non-admin accessing admin-only pages, or unknown agent
  // ID → replace with /agents and show a message.
  useEffect(() => {
    if (!user) return;
    const router = routerRef.current;
    if (!router) return;

    // Non-admin accessing admin-only pages.
    if (!isAdmin && ["settings", "harness", "network"].includes(view.type)) {
      setPermissionError("You don't have permission to view this resource.");
      router.navigate({ type: "agents" }, { force: true, replace: true });
      return;
    }

    // Unknown agent ID (after instances have loaded at least once, whatever the count).
    if (view.type === "agent" && !instancesLoading && instancesLoadedRef.current) {
      const exists = instances.some((i) => i.spec.id === view.id);
      if (!exists) {
        setAgentNotFound(`Agent "${view.id}" not found.`);
        // Replace with /agents — don't retain the bad URL.
        router.navigate({ type: "agents" }, { force: true, replace: true });
      }
    }
  }, [user, isAdmin, view.type, view.id, instancesLoading, instances.length]);

  // Replace the URL when the tab resolves to something different from what's
  // in the view (e.g. /agents/x/browser when browser is off → terminal).
  useEffect(() => {
    if (view.type !== "agent") return;
    const router = routerRef.current;
    if (!router) return;
    const instance = instances.find((i) => i.spec.id === view.id);
    if (!instance) return;
    const availableTabs = buildAvailableTabs(instance);
    const isFinishedTask = instance.spec.mode === "task" && (instance.taskStatus === "Succeeded" || instance.taskStatus === "Failed");
    const resolved = resolveTab(view, availableTabs, instance.spec.mode === "task", isFinishedTask);
    if (resolved.tab !== view.tab) {
      router.navigate(resolved, { force: true, replace: true });
    }
  }, [view.type, view.id, view.tab, instances]);

  const activeView = permissionError ? { type: "agents" } : view;
  const signIn = signInOptions({ mode: authMode, localEnabled }, sessionExpired, activeView.type);
  const signInPage = signIn.type;

  // Mobile drawer state (issue #345).
  const [drawerOpen, setDrawerOpen] = useState(false);

  let page;
  if (signInPage === "loading") {
    // 401 before GET /api/auth/config answered: wait for it.
    page = null;
  } else if (signInPage === "local") {
    // Only "local" mode has a login form.
    page = <LoginPage onLogin={handleLogin} error={loginError} />;
  } else if (signInPage === "oidc") {
    page = <OIDCLoginPage displayName={oidcDisplayName} errorCode={oidcErrorCode} localEnabled={signIn.showLocal} onLogin={handleLogin} loginError={loginError} />;
  } else if (signInPage === "expired") {
    // proxy mode: the proxy owns the session -- never a login form here.
    page = (
      <div className="flex items-center justify-center py-20">
        <div className="text-center max-w-md">
          <h2 className="font-mono text-lg font-semibold mb-2">Session expired</h2>
          <p className="text-muted-foreground text-sm mb-4">Your session expired. Reload the page to log in again.</p>
          <Button onClick={() => window.location.reload()}>Reload</Button>
        </div>
      </div>
    );
  } else if (activeView.type === "agent") {
    const instance = instances.find((i) => i.spec.id === activeView.id);
    // Resolve tab: unknown tab or unavailable tab (e.g. browser off) → default.
    const availableTabs = buildAvailableTabs(instance);
    const resolved = resolveTab(activeView, availableTabs, instance?.spec.mode === "task", instance?.taskStatus === "Succeeded" || instance?.taskStatus === "Failed");
    page = (
      <AgentPage
        key={instance?.spec?.id || activeView.id}
        instance={instance}
        instances={instances}
        onTagClick={(tag) => {
          navigate({ type: "agents" }, { replace: true });
          const params = new URLSearchParams(window.location.search);
          if (!params.getAll("tag").includes(tag)) params.append("tag", tag);
          const query = params.toString();
          window.history.replaceState(window.history.state, "", `${window.location.pathname}${query ? `?${query}` : ""}`);
        }}
        loading={instancesLoading && !instance}
        tab={resolved.tab}
        onTabChange={(tab) => navigate({ type: "agent", id: activeView.id, tab })}
        onBack={() => navigate({ type: "agents" })}
        onRefresh={refreshInstances}
        onOpenAgent={(child) => navigate({ type: "agent", id: child.spec.id })}
        onNavigate={navigate}
        onCreateHelper={openHelperTemplate}
        user={user}
        authMode={authMode}
        onTransferOwner={handleTransferOwner}
        openChatQuestions={openChatQuestions}
        chatStatus={chatStatus}
        onChatChanged={refreshChatStatus}
      />
    );
  } else if (activeView.type === "settings") {
    page = <SettingsPage authMode={authMode} isAdmin={authMode === "none" || user?.role === "admin"} group={activeView.group} onGroupChange={(group) => navigate({ type: "settings", group })} onNavigate={navigate} setLeaveGuard={setLeaveGuard} onCreateHelper={openHelperTemplate} chatStatus={chatStatus} />;
  } else if (activeView.type === "network") {
    page = <NetworkPage authMode={authMode} onCreateHelper={openHelperTemplate} setLeaveGuard={setLeaveGuard} />;
  } else if (activeView.type === "credentials") {
    page = <CredentialsPage user={user} authMode={authMode} onNavigate={navigate} onCreateHelper={openHelperTemplate} />;
  } else if (activeView.type === "chat") {
    page = <ChatPage agent={activeView.agent} team={activeView.team} conversation={activeView.conversation || ""} question={activeView.question || ""} instances={instances} instancesLoading={instancesLoading} status={chatStatus} onChanged={refreshChatStatus} onNavigate={navigate} isAdmin={authMode === "none" || user?.role === "admin"} onCreateHelper={openHelperTemplate} user={user} authMode={authMode} />;
  } else if (activeView.type === "teams") {
    page = <TeamsPage instances={instances} user={user} authMode={authMode} onNavigate={navigate} chatStatus={chatStatus} onCreateHelper={openHelperTemplate} />;
  } else if (activeView.type === "templates") {
    page = <TemplatesPage user={user} authMode={authMode} onCreate={handleCreate} onCreateHelper={openHelperTemplate} />;
  } else if (activeView.type === "webhooks") {
    page = <WebhooksPage user={user} authMode={authMode} onNavigate={navigate} onCreateHelper={openHelperTemplate} />;
  } else if (activeView.type === "webhook-detail") {
    page = <WebhookForm webhookId={activeView.id} user={user} onNavigate={navigate} />;
  } else if (activeView.type === "api-keys") {
    page = <APIKeysPage user={user} authMode={authMode} onCreateHelper={openHelperTemplate} />;
  } else if (activeView.type === "repositories") {
    page = <RepositoriesPage user={user} authMode={authMode} onCreateHelper={openHelperTemplate} />;
  } else if (activeView.type === "saved-configs") {
    page = <SavedConfigsPage onAccessFiles={(id) => navigate({ type: "saved-config-files", name: id })} user={user} authMode={authMode} onCreateHelper={openHelperTemplate} />;
  } else if (activeView.type === "saved-config-files") {
    page = (
      <ConfigFilesPage
        key={view.name}
        name={view.name}
        onBack={(opts) => navigate({ type: "saved-configs" }, opts)}
        setLeaveGuard={setLeaveGuard}
      />
    );
  } else if (activeView.type === "harness") {
    page = <HarnessPage instances={instances} onNavigate={navigate} onCreateHelper={openHelperTemplate} />;
  } else if (activeView.type === "images" || activeView.type === "image-build") {
    page = <ImagesPage onNavigate={navigate} buildId={activeView.type === "image-build" ? activeView.id : null} isAdmin={authMode === "none" || user?.role === "admin"} onCreateHelper={openHelperTemplate} />;
  } else if (permissionError) {
    page = (
      <div className="flex items-center justify-center py-20">
        <div className="text-center max-w-md">
          <h2 className="font-mono text-lg font-semibold mb-2">Access denied</h2>
          <p className="text-muted-foreground text-sm">{permissionError}</p>
        </div>
      </div>
    );
  } else {
    page = (
      <AgentsPage
        instances={instances}
        loading={instancesLoading}
        error={instancesError}
        onRefresh={refreshInstances}
        onCreate={handleCreate}
        createError={createError}
        onDismissCreateError={() => setCreateError("")}
        onOpenStatus={(inst) => navigate({ type: "agent", id: inst.spec.id, tab: "status" })}
        onOpenAgent={(inst) => navigate({ type: "agent", id: inst.spec.id, tab: inst.spec.mode === "task" ? "output" : "terminal" })}
        onOpenAgentTab={(inst, tab) => navigate({ type: "agent", id: inst.spec.id, tab })}
        onNavigate={navigate}
        showOwners={showOwners}
        onTransferOwner={handleTransferOwner}
        user={user}
        authMode={authMode}
        onCreateHelper={openHelperTemplate}
        agentNotFound={agentNotFound}
        onDismissAgentNotFound={() => setAgentNotFound("")}
        initialTemplate={helperTemplateToOpen}
        onHelperTemplateOpened={() => setHelperTemplateToOpen(null)}
        openChatQuestions={openChatQuestions}
        chatStatus={chatStatus}
      />
    );
  }

  // The agent page (TTY/Shell tabs) wants the full viewport (no centered
  // max-width column, no page padding) -- a real terminal panel should
  // fill the space it's given, same reasoning a code editor panel would.
  const isFullBleed = activeView.type === "agent" || activeView.type === "chat" || activeView.type === "saved-config-files";

  // Restore waiting screen: shown after a restore apply starts and the
  // session becomes invalid. Polls /api/version until AgentHive is back,
  // then redirects to sign-in.
  const restoreWaiting = sessionStorage.getItem("restoreWaiting") === "1";
  if (restoreWaiting) {
    return <RestoreWaiting />;
  }

  // Login view (or an unauthenticated session): no sidebar, full-width
  // centered form or prompt.
  if (signInPage || activeView.type === "login" || sessionExpired) {
    return (
      <div className="flex min-h-screen bg-background">
        <main className="flex-1 overflow-y-auto">{page}</main>
      </div>
    );
  }

  const sidebarActive = activeView.type === "saved-config-files" ? { type: "saved-configs" } : activeView;

  return (
    <div className="app-shell flex min-h-screen bg-background relative">
      <MobileHeader onToggleDrawer={() => setDrawerOpen(true)} open={drawerOpen} role="navigation" />
      <MobileDrawer
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        active={sidebarActive}
        onNavigate={navigate}
        instances={instances}
        user={user}
        onLogout={handleLogout}
        isAdmin={user === null || isAdmin}
        authMode={authMode}
        chatStatus={chatStatus}
      />
      <Sidebar
        active={sidebarActive}
        onNavigate={navigate}
        instances={instances}
        user={user}
        onLogout={handleLogout}
        isAdmin={user === null || isAdmin}
        authMode={authMode}
        collapsed={sidebarCollapsed}
        onToggleCollapsed={toggleSidebar}
        chatStatus={chatStatus}
      />
       <main className="flex-1 overflow-y-auto min-w-0 mobile-main">
        <RestoreBanner />
        {isFullBleed ? page : <div className="px-8 py-8 mobile-page-content">{page}</div>}
      </main>
    </div>
  );
}
