
import { cachedDefinition } from "./agentDefinitions.js";

export const SURFACE_AUTH = {
  tty: { username: "admin", passwordKey: "serverPassword" },
  ui: { username: "opencode", passwordKey: "serverPassword" },
  browser: { username: "admin", passwordKey: "browserPassword" },
};

export function ingressAuthForCreate(value, authDefault, available) {
  if (value) return value;
  return available && authDefault === "agenthive" ? "agenthive" : "";
}

export function hasPasswordProtectedServerURL({ opencodeAdapter, terminalIsMain, webUiExternal, webUiAuth, terminalExternal, terminalAuth }) {
  const webUiNeedsPassword = webUiExternal && webUiAuth !== "agenthive";
  const terminalNeedsPassword = terminalExternal && terminalAuth !== "agenthive";
  return webUiNeedsPassword || (terminalNeedsPassword && (opencodeAdapter || terminalIsMain));
}

// extensionSurfaces lists the agent's exposed extension surfaces
// (code-server's IDE, the web share, ...) as the server reports them in
// instance.surfaceUrls: { capability, key, label, url, username, password }.
export function extensionSurfaces(instance) {
  return Array.isArray(instance.surfaceUrls) ? instance.surfaceUrls : [];
}

// surfacePasswordKey is the passwordKey of an extension surface: a path
// into GET /api/instances/{id}/password's response (surfaces.<cap>.<key>).
export function surfacePasswordKey(surface) {
  return `surfaces.${surface.capability}.${surface.key}`;
}

export function withDefaultSurfaceAuth(capabilities, catalog = [], authDefault = "password", available = false) {
  const next = structuredClone(capabilities || {});
  for (const capability of catalog) {
    for (const setting of capability.settings || []) {
      if (setting.type !== "surface" || !setting.authModes?.includes("agenthive")) continue;
      const part = next[capability.id]?.[setting.key];
      if (part?.external === true && !part.auth) {
        part.auth = available && authDefault === "agenthive" ? "agenthive" : "password";
      }
    }
  }
  return next;
}

export function surfaceValueOnExposure(surface, external, supportsAuth, authDefault = "password", available = false) {
  const next = { ...(surface || {}), external };
  if (external && supportsAuth && !next.auth) {
    next.auth = available && authDefault === "agenthive" ? "agenthive" : "password";
  }
  return next;
}

export function surfaceAuthSelectState(surface, available, reason = "") {
  const value = surface?.auth || "password";
  return {
    value,
    agentHiveDisabled: !available,
    hint: available ? "Scripts need Password mode; AgentHive sign-in is for browsers." : reason,
    showPassword: value !== "agenthive",
  };
}

export function surfaceAuthIssueLabel(issue, instance) {
  if (issue?.capability === "terminal" && issue?.key === "tty") return "Terminal";
  if (issue?.capability === "browser" && issue?.key === "web") return "Browser";
  if (issue?.capability === "agent" && issue?.key === "web-ui") return "opencode web UI";
  const surface = extensionSurfaces(instance).find((item) => item.capability === issue?.capability && item.key === issue?.key);
  if (surface?.label) return surface.label;
  return `${issue?.capability || "Surface"}.${issue?.key || "unknown"}`;
}

// passwordFor reads one passwordKey out of the password response: a
// top-level field (serverPassword, browserPassword) or a surfaces path.
export function passwordFor(passwords, passwordKey) {
  if (!passwords) return "";
  if (!passwordKey.startsWith("surfaces.")) return passwords[passwordKey] || "";
  const [, capability, ...rest] = passwordKey.split(".");
  return passwords.surfaces?.[capability]?.[rest.join(".")] || "";
}

export function surfaceUrls(instance) {
  const definition = cachedDefinition(instance.spec.agentType);
  // The definition decides what the main URL serves: a terminal-only agent's
  // is its TTY, a web agent's is its web UI (its optional terminal has its
  // own URL). Before the definitions have loaded, fall back to the terminal
  // capability, which terminal agents always carry.
  const mainIsTTY = definition
    ? Boolean(definition.interactive?.terminal && !definition.interactive?.web)
    : instance.spec.capabilities?.terminal != null;
  const capabilities = instance.spec?.capabilities || {};
  const authFor = (capability, key) => capabilities[capability]?.[key]?.auth || "password";
  return {
    terminal: { href: mainIsTTY ? instance.url : instance.opencodeTerminalUrl, surface: "tty", auth: authFor("terminal", "tty") },
    webUi: { href: mainIsTTY ? "" : instance.url, surface: "ui", auth: instance.spec?.ingressAuth || "password" },
    browser: { href: instance.browserUrl, surface: "browser", auth: authFor("browser", "web") },
  };
}

export function passwordButtons(instance) {
  const agentType = instance.spec.agentType || "opencode";
  const urls = surfaceUrls(instance);
  const surfaces = [];

  if (urls.terminal.href && urls.terminal.auth !== "agenthive") surfaces.push("tty");
  if (urls.webUi.href && urls.webUi.auth !== "agenthive") surfaces.push("ui");
  if (urls.browser.href && urls.browser.auth !== "agenthive") surfaces.push("browser");

  const grouped = new Map();
  for (const surface of surfaces) {
    const auth = SURFACE_AUTH[surface];
    if (surface === "ui" && cachedDefinition(agentType)?.adapter !== "opencode") continue;
    const group = grouped.get(auth.passwordKey) || { passwordKey: auth.passwordKey, surfaces: [] };
    group.surfaces.push(surface);
    grouped.set(auth.passwordKey, group);
  }

  return [...grouped.values()].map(({ passwordKey, surfaces: groupSurfaces }) => {
    const usernames = groupSurfaces.map((surface) => SURFACE_AUTH[surface].username);
    let label;
    if (passwordKey === "serverPassword") {
      label = groupSurfaces.includes("ui") && groupSurfaces.includes("tty")
        ? "Copy UI/TTY password"
        : groupSurfaces.includes("ui")
          ? "Copy UI password"
          : "Copy TTY password";
    } else {
      label = "Copy browser password";
    }
    return { label, passwordKey, usernames };
  }).concat(extensionSurfaces(instance).filter((surface) => surface.password && surface.url && surface.auth !== "agenthive").map((surface) => ({
    label: `Copy ${surface.label} password`,
    passwordKey: surfacePasswordKey(surface),
    usernames: [surface.username || null],
  })));
}
