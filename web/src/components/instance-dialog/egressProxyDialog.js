export function defaultProxyChoice(mode) {
  return mode === "default" || mode === "required";
}

export function presetNamesForProxy(presets = [], proxyOn = false) {
  return presets
    .filter((preset) => (preset.spec?.attach || preset.attach) === "required" || (preset.spec?.attach || preset.attach) === "default")
    .filter((preset) => !proxyOn || (preset.spec?.attach || preset.attach) === "required" || !Boolean(preset.opensInternetDirectly ?? preset.spec?.opensInternetDirectly))
    .map((preset) => preset.metadata?.name || preset.name);
}

export function proxyChoiceChangedPresets(current, presets, proxyOn, presetsTouched) {
  return presetsTouched ? current : presetNamesForProxy(presets, proxyOn);
}
