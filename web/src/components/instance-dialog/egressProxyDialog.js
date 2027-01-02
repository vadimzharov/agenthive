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
