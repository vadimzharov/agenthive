export function parseNoProxy(value = "") {
  return [...new Set(String(value).split(/[\s,]+/).map((name) => name.trim()).filter(Boolean))];
}

export function formatNoProxy(value = []) {
  return (Array.isArray(value) ? value : parseNoProxy(value)).join(", ");
}

export function missingNoProxyPresets(value, presets = []) {
  const covered = new Set((presets || []).flatMap((preset) => preset.spec?.noProxy || preset.noProxy || []));
  return parseNoProxy(value).filter((name) => !covered.has(name));
}

export function proxyModeLabel(mode) {
  return ({ required: "Required", default: "Default", optional: "Optional" })[mode] || "Optional";
}

export function modelProxyWarning(model) {
  return model?.result === "refused" ? model : null;
}

/**
 * Format the always-skipped names. When the API provides them (source: "agenthive"),
 * render as elements. Otherwise return the default sentence.
 */
export function formatAlwaysSkipped(alwaysSkipped) {
  if (alwaysSkipped && alwaysSkipped.length > 0) {
    return alwaysSkipped.map((n) =>
      typeof n === "string" ? n : n.name
    ).join(", ");
  }
  return "this agent's own services, the Kubernetes API";
}
