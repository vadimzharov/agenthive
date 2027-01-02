import { opensInternetDirectly, presetName, presetTitle } from "../network/egressProxyFields.js";

export function effectiveEgressProxy(mode, value) {
  if (mode === "required") return true;
  if (mode === "off") return false;
  if (mode === "default") return value !== false;
  return value === true;
}

export function presetNamesForProxy(presets = [], proxyOn = false) {
  return presets
    .filter((preset) => (preset.spec?.attach || preset.attach) === "default")
    .filter((preset) => !proxyOn || !opensInternetDirectly(preset))
    .map(presetName);
}

// What a new agent or template starts with: no setting of its own, so that it
// follows the fleet mode, and the Default presets that fit.
export function newAgentNetwork(form, { mode, presets = [] }) {
  return { ...form, egressProxy: undefined, egressPresets: presetNamesForProxy(presets, effectiveEgressProxy(mode, undefined)) };
}

// Applies one change of the Network step to the form. Setting the proxy back to
// what the agent has anyway restores its stored value, so that nothing counts
// as changed. preselect: the presets still are the preselected ones of a new
// agent, so they follow the proxy choice.
export function changeProxyDialogForm(form, change, { mode, originalProxy, presets = [], preselect = false } = {}) {
  const next = { ...form };
  if (Object.hasOwn(change, "proxyOn")) {
    next.egressProxy = change.proxyOn === effectiveEgressProxy(mode, originalProxy) ? originalProxy : change.proxyOn;
    if (preselect) next.egressPresets = presetNamesForProxy(presets, change.proxyOn);
  }
  if (Object.hasOwn(change, "noProxy")) next.noProxy = change.noProxy;
  if (Object.hasOwn(change, "presets")) next.egressPresets = change.presets;
  return next;
}

// The Network row of the review: what the agent gets, in a few words each.
export function networkSummary({ mode, proxyOn, noProxy = [], presets = [], selected = [] }) {
  const named = selected.map((name) => {
    const preset = presets.find((item) => presetName(item) === name);
    return `${preset ? presetTitle(preset) : name}${mode === "required" && preset && opensInternetDirectly(preset) ? " (not applied)" : ""}`;
  });
  return [
    ...(mode === "off" ? [] : [`Egress proxy ${proxyOn ? "on" : "off"}`]),
    ...named,
    ...(proxyOn && noProxy.length ? [`Skips the proxy for ${noProxy.join(", ")}`] : []),
  ];
}
