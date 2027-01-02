import { effectivePresets, hasNoInternet } from "../network/egressProxyFields.js";

const sameList = (a = [], b = []) => a.length === b.length && a.every((item) => b.includes(item));

// What the owner can change on the agent's Network tab. proxyOn is the value
// in effect (the agent's own one, or the fleet mode's). The names and presets
// are only the agent's own, without those from presets or from the admin.
export function savedAccess(spec = {}, proxy) {
  return { proxyOn: !!proxy?.effective, noProxy: [...(spec.noProxy || [])], presets: [...(spec.egressPresets || [])] };
}

// Only what changed, so that an agent which follows the fleet mode goes on
// following it after an edit of its presets.
export function accessPayload(saved, draft) {
  return {
    ...(draft.proxyOn !== saved.proxyOn ? { egressProxy: draft.proxyOn } : {}),
    ...(sameList(draft.noProxy, saved.noProxy) ? {} : { noProxy: draft.noProxy }),
    ...(sameList(draft.presets, saved.presets) ? {} : { egressPresets: draft.presets }),
  };
}

// The preview always gets the whole draft. Without the proxy (or on an
// AgentHive version that doesn't know it) only the presets matter.
export function accessPreview(draft, mode = "off") {
  return { egressPresets: draft.presets, ...(mode === "off" ? {} : { egressProxy: mode === "required" || draft.proxyOn, noProxy: draft.noProxy }) };
}

// The names that reach the agent as NO_PROXY: its own and its presets'.
function skipped(access, presets, mode) {
  return [...new Set([...access.noProxy, ...effectivePresets({ presets, selected: access.presets, mode }).flatMap((preset) => preset.spec?.noProxy || preset.noProxy || [])])];
}

// What saving the draft means. applied is what the running agent has now.
// Presets apply at once; the proxy and the skipped names are environment
// variables of the agent's pod, so they need a restart.
export function accessChange({ saved, draft, applied, mode = "off", presets = [], restricted = false, stopped = false }) {
  const payload = accessPayload(saved, draft);
  const changed = Object.keys(payload).length > 0;
  const switches = payload.egressProxy !== undefined && draft.proxyOn !== !!applied;
  const names = changed && !switches && draft.proxyOn && !sameList(skipped(draft, presets, mode), skipped(saved, presets, mode));
  const restart = switches || names;
  if (!changed) return { payload, changed, restart, note: "" };
  if (stopped) return { payload, changed, restart: false, note: "Applies when the agent starts." };
  if (!restart) return { payload, changed, restart, note: "Applies at once, without a restart." };
  const what = switches ? `Turning the proxy ${draft.proxyOn ? "on" : "off"}` : "Changing the skipped names";
  let until = "Until then the agent keeps its current access.";
  if (payload.egressPresets) {
    until = hasNoInternet({ restricted, proxyOn: !!applied, presets, selected: draft.presets })
      ? "Presets apply at once, so the agent has no internet access until it restarts."
      : "Presets apply at once.";
  }
  return { payload, changed, restart, note: `${what} needs a restart, which stops running work. ${until}` };
}

// The banner for an agent that hasn't switched yet, or null.
export function pendingSwitch(proxy, spec = {}) {
  if (!proxy || !!proxy.effective === !!proxy.applied) return null;
  const own = typeof spec.egressProxy === "boolean";
  const when = spec.stopped ? "The agent switches when it starts." : "The agent switches at its next restart; until then it keeps the access shown here.";
  if (proxy.effective) {
    const why = proxy.mode === "required" ? "Your admin requires it." : proxy.mode === "default" && !own ? "Your admin turned it on by default." : "It’s turned on for this agent.";
    return { title: "This agent doesn’t use the proxy yet.", text: `${why} ${when}` };
  }
  const why = proxy.mode === "off" ? "Your admin turned the proxy off." : "The proxy is turned off for this agent.";
  return { title: "This agent still uses the proxy.", text: `${why} ${when}` };
}

// Which parts of this agent use the proxy.
export function proxyRoutes(capabilities = {}) {
  const has = (...ids) => ids.some((id) => capabilities?.[id] != null);
  const list = (items) => items.filter(([on]) => on).map(([, label]) => label).join(", ");
  return {
    proxied: list([[true, "Agent, Terminal"], [has("toolbox"), "Toolbox"], [has("browser", "browser-headless"), "Browser"], [has("buildkit"), "Docker builds"]]),
    app: has("k8s-sandbox") ? "Kubernetes sandbox. Its apps need the proxy variables, which the agent sets on them." : "",
    internal: list([[true, "Its own services"], [has("buildkit"), "build service"], [has("agenthive-access", "chat"), "AgentHive API"], [has("k8s-sandbox"), "Kubernetes API"]]),
  };
}

// The effective NO_PROXY list, grouped by where the names come from.
export function skippedNames(noProxy = [], presetTitles = {}) {
  const groups = new Map();
  for (const entry of noProxy || []) {
    const from = entry.source === "preset" ? `From the preset “${presetTitles[entry.preset] || entry.preset}”` : entry.source === "agent" ? "Set for this agent" : "Always skipped";
    const names = groups.get(from) || [];
    if (!names.includes(entry.value)) names.push(entry.value);
    groups.set(from, names);
  }
  // The agent's own names first, those of its presets next.
  const order = (from) => (from === "Set for this agent" ? 0 : from === "Always skipped" ? 2 : 1);
  return [...groups].map(([from, names]) => ({ from, names })).sort((a, b) => order(a.from) - order(b.from));
}

// True when the agent's network shows what was saved. Presets that don't
// apply because of the proxy never appear there.
export function accessApplied(network, draft, presets = []) {
  const proxy = network?.egressProxy;
  if (!network || (proxy && proxy.mode !== "off" && !!proxy.effective !== draft.proxyOn)) return false;
  const listed = network.effectivePresets || [];
  const required = listed.filter((preset) => preset.source === "required").map((preset) => preset.name);
  const direct = proxy?.mode === "required" ? presets.filter((preset) => preset.opensInternetDirectly).map((preset) => preset.metadata?.name || preset.name) : [];
  const counts = (name) => !required.includes(name) && !direct.includes(name);
  return sameList(listed.map((preset) => preset.name).filter(counts), draft.presets.filter(counts));
}
