// Agent picker logic for the Create/Edit dialog (#865).
// Pure functions, no React. Consumes the agent definition catalog entries
// returned by GET /api/agent-definitions.

// Returns valid built-in definitions whose modes contain the given mode,
// in catalog order. A definition with missing or empty modes supports both.
export function builtInTiles(definitions, mode) {
  return (definitions || [])
    .filter((d) => d.valid && d.origin === "built-in" && supportsMode(d.modes, mode))
    .map(tileFromDefinition);
}

// Returns valid custom definitions whose modes contain the given mode,
// in catalog order. A definition with missing or empty modes supports both.
export function customAgents(definitions, mode) {
  return (definitions || [])
    .filter((d) => d.valid && d.origin !== "built-in" && supportsMode(d.modes, mode))
    .map(tileFromDefinition);
}

// Case-insensitive search on displayName, summary, and the definition name / agentType.
export function searchAgents(list, query) {
  if (!query || query.trim() === "") return list;
  const q = query.toLowerCase();
  return list.filter((a) => {
    return (
      (a.displayName || "").toLowerCase().includes(q) ||
      (a.summary || "").toLowerCase().includes(q) ||
      (a.name || "").toLowerCase().includes(q) ||
      (a.agentType || "").toLowerCase().includes(q)
    );
  });
}

// Given the current definitions, a selected agentType, and a mode, returns
// { agentType, cleared }. Keeps the selection if it still supports the mode;
// otherwise falls back to the first supported built-in tile (or "" if none)
// with cleared: true.
export function resolveSelectionForMode(definitions, agentType, mode) {
  const def = (definitions || []).find((d) => d.agentType === agentType);
  if (def && def.valid && supportsMode(def.modes, mode)) {
    return { agentType, cleared: false };
  }
  // Fall back to first supported built-in tile.
  const tiles = builtInTiles(definitions, mode);
  if (tiles.length > 0) {
    return { agentType: tiles[0].agentType, cleared: true };
  }
  return { agentType: "", cleared: true };
}

// For the edit dialog: returns the custom definition's display data, or a
// raw agentType fallback when the definition is missing.
export function lockedTile(definitions, agentType) {
  const def = (definitions || []).find((d) => d.agentType === agentType);
  if (def) {
    return tileFromDefinition(def);
  }
  return {
    agentType,
    displayName: agentType,
    hiveLabel: agentType.slice(0, 2).toUpperCase(),
    summary: "",
    hint: "",
    icon: null,
  };
}

// --- Internal helpers ---

export function eventTargetIsAgentPickerPopup(target) {
  return Boolean(target?.closest?.("[data-agent-picker-popup]"));
}

function supportsMode(modes, mode) {
  return !modes || modes.length === 0 || modes.includes(mode);
}

function tileFromDefinition(d) {
  return {
    agentType: d.agentType,
    name: d.name,
    displayName: d.displayName || d.agentType || "",
    hiveLabel: d.hiveLabel || "",
    summary: d.summary || "",
    hint: d.hint || "",
    icon: d.icon || null,
  };
}
