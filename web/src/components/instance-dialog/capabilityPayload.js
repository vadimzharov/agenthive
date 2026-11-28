import { isBuiltIn } from "./capabilityCompat.js";

const CLAUDE_CODEX_TERMINAL_AGENTS = new Set(["claude", "codex"]);

function cloneSettings(settings = {}) {
  return JSON.parse(JSON.stringify(settings));
}

function cleanSettings(settings = {}) {
  const result = {};
  for (const [key, value] of Object.entries(settings)) {
    if (key === "passwordSet") continue;
    if (key === "password" && (value === "" || value == null)) continue;
    if (value && typeof value === "object" && !Array.isArray(value)) {
      result[key] = cleanSettings(value);
    } else {
      result[key] = value;
    }
  }
  return result;
}

function equal(left, right) {
  return JSON.stringify(left) === JSON.stringify(right);
}

export function capabilitiesFromInstance(instance) {
  const capabilities = instance?.spec?.capabilities;
  const result = {};
  if (capabilities && typeof capabilities === "object") {
    for (const [id, settings] of Object.entries(capabilities)) {
      if (settings != null) {
        result[id] = cloneSettings(settings);
      }
    }
  }
  // Backfill toolbox from flat field if not in capabilities map (legacy instances)
  if (!Object.hasOwn(result, "toolbox")) {
    const spec = instance?.spec;
    if (spec && "toolboxDisabled" in spec && spec.toolboxDisabled !== true) {
      result.toolbox = { delivery: spec.toolsDeliveryMode || "copy" };
    }
  }
  // Backfill terminal from ingressHost for claude/codex (legacy instances)
  if (!Object.hasOwn(result, "terminal")) {
    const spec = instance?.spec;
    if (spec && (spec.agentType === "claude" || spec.agentType === "codex")) {
      result.terminal = buildTerminalTty(spec.ingressHost);
    }
  }
  return result;
}

function buildTerminalTty(host) {
  if (!host) return { tty: { external: false } };
  return { tty: { external: true, host } };
}

export function capabilityIdsForDisplay(selected) {
  return Object.keys(selected || {});
}

export function dropBuiltInCapabilities(selected, catalog, agentType) {
  const result = {};
  for (const [id, settings] of Object.entries(selected || {})) {
    const cap = catalog.find((c) => c.id === id);
    // Terminal is now accepted for claude/codex (it's a default capability),
    // so don't drop it. Only drop built-in caps that are NOT terminal.
    if (cap && isBuiltIn(cap, agentType) && id !== "terminal") continue;
    result[id] = settings;
  }
  return result;
}

export function createCapabilitiesPayload(selected) {
  return Object.fromEntries(
    Object.entries(selected || {}).map(([id, settings]) => [id, cleanSettings(settings)])
  );
}

function deepDiff(previous, next) {
  const changes = {};
  for (const [key, value] of Object.entries(next)) {
    if (value && typeof value === "object" && !Array.isArray(value)
      && previous[key] && typeof previous[key] === "object" && !Array.isArray(previous[key])) {
      const nested = deepDiff(previous[key], value);
      if (Object.keys(nested).length > 0) {
        // Surface turned off: only send {external: false}
        if (value.external === false && previous[key]?.external === true) {
          changes[key] = { external: false };
        } else {
          changes[key] = nested;
        }
      }
    } else if (!equal(previous[key], value)) {
      changes[key] = value;
    }
  }
  return changes;
}

export function updateCapabilitiesPayload(baseline, current, agentType) {
  const before = baseline || {};
  const after = current || {};
  const result = {};
  const terminalBuiltIn = CLAUDE_CODEX_TERMINAL_AGENTS.has(agentType);
  for (const id of new Set([...Object.keys(before), ...Object.keys(after)])) {
    // Skip synthesized terminal for claude/codex (it's derived from ingressHost).
    if (terminalBuiltIn && id === "terminal") continue;
    if (!(id in after)) {
      result[id] = null;
      continue;
    }
    if (!(id in before)) {
      result[id] = cleanSettings(after[id]);
      continue;
    }
    const previous = cleanSettings(before[id]);
    const next = cleanSettings(after[id]);
    const changes = deepDiff(previous, next);
    if (Object.keys(changes).length > 0) result[id] = changes;
  }
  return result;
}
