import { surfaceUrls, extensionSurfaces, SURFACE_AUTH } from "./surfaceAuth.js";
import { cachedDefinition } from "./agentDefinitions.js";

// Connection surface types and their labels.
const CONNECTION_SURFACES = [
  { key: "terminal", label: "Terminal" },
  { key: "webUi", label: "Web UI" },
  { key: "browser", label: "Browser" },
];

// Returns the list of connection items for an instance. Each item has:
//   { name, url, username, passwordKey, passwordKeyLabel }
// passwordKey is set only when the surface has password auth.
// Extension surfaces (code-server IDE, Web share, etc.) are also included.
export function connectionItems(inst) {
  const urls = surfaceUrls(inst);
  const items = [];

  for (const { key, label } of CONNECTION_SURFACES) {
    const url = urls[key];
    if (!url || !url.href) continue;
    const auth = SURFACE_AUTH[url.surface];
    const signIn = url.auth === "agenthive";
    items.push({
      name: label,
      url: url.href,
      username: signIn ? null : auth?.username || null,
      passwordKey: signIn ? null : auth?.passwordKey || null,
      signIn,
    });
  }

  // Extension surfaces (code-server IDE, Web share, etc.)
  // Skip proxy-only surfaces (no external URL) — they appear as tabs on
  // the agent page, not as external connections.
  for (const surface of extensionSurfaces(inst)) {
    if (!surface.url) continue;
    items.push({
      name: surface.label,
      url: surface.url,
      username: surface.auth === "agenthive" ? null : surface.username || null,
      passwordKey: surface.auth === "agenthive" || !surface.password ? null : `surfaces.${surface.capability}.${surface.key}`,
      signIn: surface.auth === "agenthive",
    });
  }

  return items;
}

// Returns the disabled reason for the Connections button, or empty string
// if it's enabled. A stopped or still-starting agent gets a reason even when
// it has URLs: the API keeps returning an agent's URLs from its stored spec
// while it's stopped, and none of them answer then (#857).
export function unexposedSurfaceReason(inst, catalog = []) {
  const capabilities = inst.spec?.capabilities || {};
  for (const capability of catalog) {
    const values = capabilities[capability.id];
    if (values == null) continue;
    for (const setting of capability.settings || []) {
      if (setting.type !== "surface" || values[setting.key]?.external === true) continue;
      return `No connections: turn on ${setting.label || setting.key} in the ${capability.displayName || capability.id} capability`;
    }
  }
  return "";
}

export function connectionsDisabledReason(inst, catalog = []) {
  const phase = inst.phase;
  if (phase === "Deleting") {
    return "No connections: the agent is being deleted";
  }
  if (phase === "BackingUp") {
    return "No connections: the agent is stopped for a backup";
  }
  if (phase === "Restoring") {
    return "No connections: the agent was restored from a backup and isn't connected yet";
  }
  if (phase === "NotDeployed") {
    return "No connections: the agent was restored from a backup without its volumes; start it";
  }
  if (inst.spec?.stopped === true || phase === "Stopped" || phase === "Stopping") {
    return "No connections: start the agent";
  }
  if (phase === "Provisioning" || phase === "Updating" || phase === "Starting") {
    return "No connections yet: the agent is still starting";
  }
  if (connectionItems(inst).length === 0) {
    return unexposedSurfaceReason(inst, catalog) || "No connections: the agent has no URLs yet";
  }
  return "";
}
