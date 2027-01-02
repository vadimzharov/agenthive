import { presetCondition, presetIsInvalid, presetRuleSummaries } from "./egressPresetHelpers.js";

export const presetName = (preset) => preset?.metadata?.name || preset?.name || "";
export const presetTitle = (preset) => preset?.spec?.displayName || preset?.displayName || presetName(preset);
const attachOf = (preset) => preset?.spec?.attach || preset?.attach || "optional";
const noProxyOf = (preset) => preset?.spec?.noProxy || preset?.noProxy || [];
export const opensInternetDirectly = (preset) => !!(preset?.opensInternetDirectly ?? preset?.spec?.opensInternetDirectly);

// ---- Skip the proxy for (NO_PROXY) ----

export function parseNoProxy(text = "") {
  return [...new Set(String(text).split(/[\s,]+/).filter(Boolean))];
}

export function formatNoProxy(names = []) {
  return (names || []).join(", ");
}

// The text to show in the field when the list outside is `names`. Text that
// means the same list stays as typed, so a comma or a space isn't removed
// while the user types the next name.
export function syncNoProxyText(text, names = []) {
  return parseNoProxy(text).join() === (names || []).join() ? text : formatNoProxy(names);
}

const LABEL = "[a-z0-9]([-a-z0-9]*[a-z0-9])?";
const NAME = new RegExp(`^\\.?${LABEL}(\\.${LABEL})*\\.?$`);
const isIP = (name) => /^\d+(\.\d+){3}$/.test(name) ? name.split(".").every((part) => Number(part) <= 255) : /^[0-9a-f:.]+$/i.test(name) && name.split(":").length > 2;

// The server's rules (ValidateNoProxyEntries), so that the user sees a
// mistake before saving. "" means the list is fine.
export function noProxyError(names = []) {
  if (names.length > 32) return "Enter at most 32 names.";
  const wrong = names.find((name) => !isIP(name) && (!NAME.test(name) || /^[\d.]+$/.test(name)));
  return wrong ? `“${wrong}” isn’t a host name, a name that starts with a dot, or a single IP address.` : "";
}

const covers = (entry, name) => entry === name || (entry.startsWith(".") && name.endsWith(entry));

// Names that none of these presets lists. A preset may still open them.
export function namesWithoutPreset(names = [], presets = []) {
  const listed = presets.flatMap(noProxyOf);
  return names.filter((name) => !listed.some((entry) => covers(entry, name)));
}

// ---- Presets ----

// The presets that apply to an agent with this selection. Presets with attach
// mode Required always apply. With the proxy mode Required, presets that open
// the internet directly never do.
export function effectivePresets({ presets = [], selected = [], mode }) {
  return presets.filter((preset) => (attachOf(preset) === "required" || selected.includes(presetName(preset)))
    && !(mode === "required" && opensInternetDirectly(preset)));
}

// What one preset's row shows.
export function presetRow({ preset, mode, proxyOn, selected = [] }) {
  const name = presetName(preset);
  const direct = proxyOn && opensInternetDirectly(preset);
  const required = attachOf(preset) === "required";
  const invalid = presetIsInvalid(preset);
  const rules = presetRuleSummaries(preset).map((line) => line.replace(/^→\s*/, ""));
  const row = { name, title: presetTitle(preset), checked: required || selected.includes(name), disabled: required, pill: "", notes: [], rules, problem: "", warning: "" };
  if (direct && mode === "required") {
    return { ...row, checked: false, disabled: true, pill: "Not with the proxy", notes: ["Opens the internet directly. Your admin requires the proxy."], rules: [] };
  }
  if (required) row.notes.push("Required by your admin");
  if (invalid) {
    row.problem = presetCondition(preset)?.message || "Invalid";
    row.disabled = required || !row.checked;
  }
  if (proxyOn && noProxyOf(preset).length) row.notes.push(`Skips the proxy for ${noProxyOf(preset).join(", ")}`);
  if (direct) {
    row.pill = "Around the proxy";
    if (row.checked) row.warning = required
      ? "With this preset, the agent can go around the proxy."
      : "With this preset, the agent can go around the proxy. Remove it to send all web traffic through the proxy.";
  }
  return row;
}

// Selected presets that no longer exist.
export function missingPresets(selected = [], presets = []) {
  const known = presets.map(presetName);
  return selected.filter((name) => !known.includes(name));
}

// ---- Warnings ----

// model is the server's answer about the agent's model (result, host, presets,
// needsNoProxy). null means there is nothing to warn about.
export function modelProblem(model, presets = []) {
  if (!model?.host) return null;
  const refused = model.result === "refused";
  if (!refused && !(model.result === "opened" && model.needsNoProxy)) return null;
  const preset = refused ? model.presets?.[0] || "" : "";
  const known = presets.find((item) => presetName(item) === preset);
  return { host: model.host, needsPreset: refused, preset, presetTitle: known ? presetTitle(known) : preset, needsName: !!model.needsNoProxy };
}

// The change that fixes a model problem: the preset, the name, or both.
export function fixModelProblem(problem, { selected = [], noProxy = [] }) {
  const add = (list, value) => (list.includes(value) ? list : [...list, value]);
  return {
    ...(problem.preset ? { presets: add(selected, problem.preset) } : {}),
    ...(problem.needsName ? { noProxy: add(noProxy, problem.host) } : {}),
  };
}

// True if the agent ends up without any way to the internet: egress is
// Restricted, it doesn't use the proxy, and no preset opens the internet.
export function hasNoInternet({ restricted, proxyOn, presets = [], selected = [] }) {
  return !!restricted && !proxyOn && !effectivePresets({ presets, selected }).some(opensInternetDirectly);
}

export function proxyModeLabel(mode) {
  return { required: "Required", default: "Default", optional: "Optional" }[mode] || "";
}
