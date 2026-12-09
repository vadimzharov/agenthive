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
    items.push({
      name: label,
      url: url.href,
      username: auth?.username || null,
      passwordKey: auth?.passwordKey || null,
    });
  }

  // Extension surfaces (code-server IDE, Web share, etc.)
  for (const surface of extensionSurfaces(inst)) {
    items.push({
      name: surface.label,
      url: surface.url,
      username: surface.username || null,
      passwordKey: surface.password ? `surfaces.${surface.capability}.${surface.key}` : null,
    });
  }

  return items;
}

// Returns the disabled reason for the Connections button, or empty string
// if it's enabled.
export function connectionsDisabledReason(inst) {
  const items = connectionItems(inst);
  if (items.length === 0) {
    if (inst.phase === "Provisioning" || inst.phase === "Updating") {
      return "No connections yet: the agent is still starting";
    }
    if (inst.spec?.stopped === true || inst.phase === "Stopped") {
      return "No connections: start the agent";
    }
    return "No connections: the agent has no URLs yet";
  }
  return "";
}
