export function isBuiltIn(capability, agentType) {
  return (capability.compatibility?.builtInFor || []).includes(agentType);
}

function isCompatible(capability, agentType, mode) {
  const compatibility = capability.compatibility || {};
  return (compatibility.agentTypes || []).some((type) => type === "*" || type === agentType) &&
    (compatibility.modes || []).includes(mode);
}

export function isOfferable(capability, agentType, mode) {
  return isCompatible(capability, agentType, mode) && !isBuiltIn(capability, agentType);
}

export function pruneCapabilities(selected, catalog, agentType, mode) {
  const catalogMap = new Map(catalog.map((c) => [c.id, c]));
  const result = {};
  for (const [id, settings] of Object.entries(selected || {})) {
    const cap = catalogMap.get(id);
    if (!cap) {
      // Unknown capability: keep it, we can't guess.
      result[id] = settings;
      continue;
    }
    if (!isBuiltIn(cap, agentType) && isCompatible(cap, agentType, mode)) {
      result[id] = settings;
    }
  }
  return result;
}
