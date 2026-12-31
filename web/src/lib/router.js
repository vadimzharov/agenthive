// Hand-rolled SPA router (issue #252). No external dependency.
// Provides parseLocation() and pathForView() for the URL ↔ view mapping,
// plus a createRouter() helper that wires pushState/popstate into App.jsx.

// Valid agent tab names.
const AGENT_TABS = ["terminal", "shell", "files", "browser", "ide", "status", "chat", "tasks", "metrics", "network"];

// Agent tabs in display order; default tab is the first one the instance
// actually has (terminal for regular instances, output for tasks).
const AGENT_TAB_ORDER = ["terminal", "shell", "browser", "ide", "chat", "tasks", "status", "metrics", "network", "output"];

/**
 * Parse a URL pathname into a view object.
 * Returns null for paths that don't match any known route.
 */
export function parseLocation(location) {
  const base = new URL(location, "http://localhost").pathname;
  const segments = base.split("/").filter(Boolean);

  // /agents
  if (segments.length === 1 && segments[0] === "agents") {
    return { type: "agents" };
  }

  // /agents/<id>  (no tab: App replaces it with the instance's default tab)
  if (segments.length === 2 && segments[0] === "agents") {
    return { type: "agent", id: decodeURIComponent(segments[1]) };
  }

  // /agents/<id>/output  (task output — renders as agent view's output tab)
  if (segments.length === 3 && segments[0] === "agents" && segments[2] === "output") {
    return { type: "agent", id: decodeURIComponent(segments[1]), tab: "output" };
  }

  // /agents/<id>/<tab>
  if (segments.length === 3 && segments[0] === "agents") {
    const id = decodeURIComponent(segments[1]);
    const tab = segments[2];
    return { type: "agent", id, tab };
  }

  // /network
  if (segments.length === 1 && segments[0] === "network") {
    return { type: "network" };
  }

  // /settings
  if (segments.length === 1 && segments[0] === "settings") {
    return { type: "settings", group: "defaults" };
  }

  // /settings/<group>
  if (segments.length === 2 && segments[0] === "settings") {
    const groups = ["defaults", "storage", "routing", "policy", "users", "sandbox-permissions", "ask-helper", "chat", "backup", "status"];
    return { type: "settings", group: groups.includes(segments[1]) ? segments[1] : "defaults" };
  }

  // /credentials
  if (segments.length === 1 && segments[0] === "credentials") {
    return { type: "credentials" };
  }

  // /chat, /chat/conversations/<id>, /chat/questions/<id>
  if ((segments.length === 1 || segments.length === 3) && segments[0] === "chat") {
    const params = new URL(location, "http://localhost").searchParams;
    const agent = params.get("agent") || "";
    const team = params.get("team") || "";
    const view = { type: "chat", ...(agent ? { agent } : {}), ...(team ? { team } : {}) };
    if (segments.length === 3 && segments[1] === "conversations") view.conversation = decodeURIComponent(segments[2]);
    if (segments.length === 3 && segments[1] === "questions") view.question = decodeURIComponent(segments[2]);
    if (segments.length === 3 && !view.conversation && !view.question) return null;
    return view;
  }

  // /templates
  if (segments.length === 1 && segments[0] === "templates") {
    return { type: "templates" };
  }

  // /api-keys
  if (segments.length === 1 && segments[0] === "api-keys") {
    return { type: "api-keys" };
  }

  // /repositories
  if (segments.length === 1 && segments[0] === "repositories") {
    return { type: "repositories" };
  }

  // /saved-configs
  if (segments.length === 1 && segments[0] === "saved-configs") {
    return { type: "saved-configs" };
  }

  // /saved-configs/<config-id>/files
  if (segments.length === 3 && segments[0] === "saved-configs" && segments[2] === "files") {
    return { type: "saved-config-files", name: decodeURIComponent(segments[1]) };
  }

  // /teams
  if (segments.length === 1 && segments[0] === "teams") {
    return { type: "teams" };
  }

  // /harness
  if (segments.length === 1 && segments[0] === "harness") {
    return { type: "harness" };
  }

  // /webhooks
  if (segments.length === 1 && segments[0] === "webhooks") {
    return { type: "webhooks" };
  }

  // /webhooks/<id>
  if (segments.length === 2 && segments[0] === "webhooks") {
    return { type: "webhook-detail", id: decodeURIComponent(segments[1]) };
  }
  if (segments.length === 1 && segments[0] === "images") {
    return { type: "images" };
  }
  if (segments.length === 3 && segments[0] === "images" && segments[1] === "builds") {
    return { type: "image-build", id: decodeURIComponent(segments[2]) };
  }

  // /login
  if (segments.length === 1 && segments[0] === "login") {
    return { type: "login" };
  }

  return null;
}

/**
 * Build a URL pathname from a view object.
 */
export function pathForView(view) {
  switch (view.type) {
    case "agents":
      return "/agents";
    case "agent": {
      const id = encodeURIComponent(view.id);
      const tab = view.tab || "terminal";
      return `/agents/${id}/${tab}`;
    }
    case "network":
      return "/network";
    case "settings":
      return `/settings/${view.group || "defaults"}`;
    case "credentials":
      return "/credentials";
    case "chat": {
      const params = new URLSearchParams();
      if (view.agent) params.set("agent", view.agent);
      if (view.team) params.set("team", view.team);
      const query = params.toString();
      const base = query ? `/chat?${query}` : "/chat";
      if (view.conversation) return `/chat/conversations/${encodeURIComponent(view.conversation)}${query ? `?${query}` : ""}`;
      if (view.question) return `/chat/questions/${encodeURIComponent(view.question)}${query ? `?${query}` : ""}`;
      return base;
    }
    case "templates":
      return "/templates";
    case "api-keys":
      return "/api-keys";
    case "repositories":
      return "/repositories";
    case "saved-configs":
      return "/saved-configs";
    case "saved-config-files":
      return `/saved-configs/${encodeURIComponent(view.name)}/files`;
    case "teams":
      return "/teams";
    case "harness":
      return "/harness";
    case "webhooks":
      return "/webhooks";
    case "webhook-detail":
      return `/webhooks/${encodeURIComponent(view.id)}`;
    case "images":
      return "/images";
    case "image-build":
      return `/images/builds/${encodeURIComponent(view.id)}`;
    case "login":
      return "/login";
    default:
      return "/agents";
  }
}

/**
 * Resolve a view with a canonical tab. For agent views: if the tab is
 * unknown or the instance doesn't have it (e.g. browser off), fall back
 * to the default tab. Finished tasks always resolve to Output.
 *
 * @param {object} view - The view object (may have an invalid tab)
 * @param {Array} availableTabs - Array of tab IDs the instance actually has
 *   (e.g. ["terminal", "shell", "status"] or ["terminal", "shell", "browser", "status"])
 * @param {boolean} isTask - Whether this is a task instance
 * @returns {object} The view with a valid tab
 */
const POD_TABS = ["terminal", "shell", "browser"];

/**
 * Build the list of available tabs for an instance.
 *
 * @param {object} instance - The instance object
 * @returns {Array} Array of tab IDs
 */
export function buildAvailableTabs(instance) {
  const spec = instance?.spec;
  if (!spec) return ["terminal", "shell", "status", "metrics", "network"];
  const hasBrowser = spec.capabilities?.browser != null;
  const hasIDE = spec.mode === "persistent" && spec.capabilities?.["code-server"] != null;
  const proxySurfaces = (instance?.surfaceUrls || []).filter((s) => s.proxy).map((s) => `surface:${s.capability}:${s.key}`);
  return [
    "terminal",
    "shell",
    ...(spec.mode === "persistent" ? ["files"] : []),
    ...(hasBrowser ? ["browser"] : []),
    ...(hasIDE ? ["ide"] : []),
    ...proxySurfaces,
    ...(hasChatTab(instance) ? ["chat"] : []),
    ...(spec.mode !== "task" ? ["tasks"] : []),
    "status",
    "metrics",
    "network",
  ];
}

// Task agents can't have Chat conversations.
export function hasChatTab(instance) {
  return instance?.spec?.mode !== "task" && instance?.spec?.capabilities?.chat != null;
}

export function resolveTab(view, availableTabs, isTask, isFinishedTask = false) {
  if (view.type !== "agent") return view;

  const tabs = availableTabs || AGENT_TABS;
  const fallback = isTask ? "output" : "terminal";
  if (!view.tab) {
    return { ...view, tab: fallback };
  }

  // A finished task has no pod: its pod tabs (TTY, Bash, Browser) send you
  // to Output. Status still works, it reads the instance record (#251).
  if (isTask && isFinishedTask && POD_TABS.includes(view.tab)) {
    return { ...view, tab: "output" };
  }

  // A finished task also has a Workspace tab (#294): a helper shell on its
  // workspace volume. It isn't a pod tab and only exists once the task ended.
  if (tabs.includes(view.tab) || (isTask && view.tab === "output") || (isTask && isFinishedTask && view.tab === "workspace")) {
    return view;
  }

  return { ...view, tab: fallback };
}

/**
 * Create a router that integrates with the browser history API.
 *
 * @param {object} opts
 * @param {function} opts.setView - Callback to set the current view
 * @param {function} opts.getLeaveGuard - Returns the current leave guard (or null)
 * @param {function} opts.getCurrentView - Returns the current view (for popstate undo)
 * @param {function} opts.pathForViewFn - pathForView function to use (allows injecting defaults)
 * @returns {object} Router with navigate, setLoginRedirect, getLoginRedirect
 */
export function createRouter({ setView, getLeaveGuard, getCurrentView, pathForViewFn }) {
  const _pathForView = pathForViewFn || pathForView;
  let loginRedirect = null;

  /**
   * Navigate to a new view, updating the URL via pushState.
   * Runs the leave guard first; returns false if cancelled.
   *
   * @param {object} next - View object
   * @param {object} [opts] - Options
   * @param {boolean} [opts.force] - Skip leave guard
   * @param {boolean} [opts.replace] - Use replaceState instead of pushState
   * @returns {boolean} false if navigation was cancelled
   */
  function navigate(next, { force = false, replace = false } = {}) {
    if (!force) {
      const guard = getLeaveGuard?.();
      if (guard && !guard()) return false;
    }

    const path = _pathForView(next);
    const method = replace ? history.replaceState : history.pushState;
    method.call(history, { view: next }, "", path);
    setView(next);
    return true;
  }

  /**
   * Store the current URL as the redirect target for login.
   * Never stores /login — signing in from the login page should not
   * redirect back to it (issue #729).
   */
  function setLoginRedirect(pathOverride = null) {
    const path = pathOverride || (window.location.pathname + window.location.search);
    if (path.startsWith("/login")) return;
    if (!path.startsWith("/") || path.startsWith("//") || path.startsWith("/\\") || /[\u0000-\u001f\u007f]/.test(path)) return;
    loginRedirect = path;
  }

  /**
   * Get and clear the stored login redirect target.
   */
  function getLoginRedirect() {
    const redirect = loginRedirect;
    loginRedirect = null;
    return redirect;
  }

  /**
   * Handle popstate (Back/Forward). Parse the new URL, run the leave
   * guard (if it returns false, push the current state back), and set
   * the view.
   */
  function onPopState(event) {
    // popstate can't be cancelled, so we handle it by pushing back
    // if the guard rejects.
    const view = parseLocation(window.location);
    if (!view) {
      // Unknown path → replace with agents
      history.replaceState({ view: { type: "agents" } }, "", "/agents");
      setView({ type: "agents" });
      return;
    }

    const guard = getLeaveGuard?.();
    if (guard && !guard()) {
      // Push the current URL back to undo the Back/Forward
      const currentView = getCurrentView?.() || { type: "agents" };
      const currentPath = _pathForView(currentView);
      history.pushState({ view: currentView }, "", currentPath);
      return;
    }

    setView(view);
  }

  return { navigate, setLoginRedirect, getLoginRedirect, onPopState };
}
