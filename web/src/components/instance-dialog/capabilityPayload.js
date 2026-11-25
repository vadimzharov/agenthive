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
  if (!capabilities || typeof capabilities !== "object") return {};
  return Object.fromEntries(
    Object.entries(capabilities)
      .filter(([, settings]) => settings != null)
      .map(([id, settings]) => [id, cloneSettings(settings)])
  );
}

export function createCapabilitiesPayload(selected) {
  return Object.fromEntries(
    Object.entries(selected || {}).map(([id, settings]) => [id, cleanSettings(settings)])
  );
}

export function updateCapabilitiesPayload(baseline, current) {
  const before = baseline || {};
  const after = current || {};
  const result = {};
  for (const id of new Set([...Object.keys(before), ...Object.keys(after)])) {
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
    const changes = {};
    for (const [key, value] of Object.entries(next)) {
      if (!equal(previous[key], value)) changes[key] = value;
    }
    for (const [key, value] of Object.entries(changes)) {
      if (value && typeof value === "object" && !Array.isArray(value) && value.external === false && previous[key]?.external === true) {
        changes[key] = { external: false };
      }
    }
    if (Object.keys(changes).length > 0) result[id] = changes;
  }
  return result;
}
