export function effectiveEgressProxy(mode, value) {
  if (mode === "required") return true;
  if (mode === "off") return false;
  if (mode === "default") return value !== false;
  return value === true;
}

export function presetNamesForProxy(presets = [], proxyOn = false) {
  return presets
    .filter((preset) => (preset.spec?.attach || preset.attach) === "default")
    .filter((preset) => !proxyOn || !Boolean(preset.opensInternetDirectly ?? preset.spec?.opensInternetDirectly))
    .map((preset) => preset.metadata?.name || preset.name);
}

export function proxyChoiceChangedPresets(current, presets, proxyOn, presetsTouched) {
  return presetsTouched ? current : presetNamesForProxy(presets, proxyOn);
}

export function initializeProxyDialogForm(form, { mode, presets = [], isNew = false, isTemplate = false, proxyAvailable = true }) {
  if (!isNew || isTemplate || !proxyAvailable) return form;
  return { ...form, egressProxy: undefined, egressPresets: presetNamesForProxy(presets, effectiveEgressProxy(mode, undefined)) };
}

export function changeProxyDialogForm(form, change, { mode, originalProxy, existing = false } = {}) {
  const next = { ...form };
  if (Object.hasOwn(change, "proxyOn")) {
    const storedValue = existing ? originalProxy : undefined;
    next.egressProxy = change.proxyOn === effectiveEgressProxy(mode, storedValue) ? storedValue : change.proxyOn;
  }
  if (Object.hasOwn(change, "noProxy")) next.noProxy = change.noProxy;
  if (Object.hasOwn(change, "presets")) next.egressPresets = change.presets;
  return next;
}
