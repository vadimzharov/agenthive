export const PROXY_MODES = [["off", "Off"], ["optional", "Optional"], ["default", "Default"], ["required", "Required"]];

export const MODE_TEXT = {
  off: "No agent uses the proxy.",
  optional: "Owners can turn the proxy on for an agent. New agents start without it.",
  default: "New agents start with the proxy on, and without presets that open the internet directly. Owners can change both.",
  required: "Every agent uses the proxy. Presets that open the internet directly can’t be used.",
};

const agents = (count) => `${count} ${count === 1 ? "agent" : "agents"}`;
const some = (names, limit = 10) => `${names.slice(0, limit).join(", ")}${names.length > limit ? ` and ${names.length - limit} more` : ""}`;

// What the Egress proxy card shows. saved is the mode in effect, draft the
// one selected on the page. Agents follow the saved mode, and switch only
// when they restart, so their numbers don't depend on the draft.
export function proxyCard({ proxy, agents: used = {}, saved = "off", draft = saved }) {
  const installed = !!proxy?.installed;
  const ready = proxy?.readyPods || 0;
  const desired = proxy?.desiredPods || 0;
  const running = installed && ready > 0;
  const using = used?.using || 0;
  const total = used?.total || 0;
  const pending = used?.pending || [];
  const active = saved !== "off" || using > 0;
  const card = { installed, running, showModes: installed || saved !== "off" || draft !== "off", modeText: MODE_TEXT[draft] || MODE_TEXT.off, status: "", problem: "", waiting: "", limits: draft !== "off" };
  if (installed) {
    const pods = `${ready} of ${desired} ${desired === 1 ? "pod" : "pods"}`;
    card.status = running ? `Running, ${pods}. ${using ? `${using} of ${agents(total)} ${using === 1 ? "uses" : "use"} it.` : "No agent uses it."}` : `Not running, ${pods}.`;
  }
  if (!running && using > 0) {
    card.problem = { title: `${agents(using)} ${using === 1 ? "has" : "have"} no internet access.`, text: "That usually includes the model. Internet access comes back when the proxy runs again." };
  } else if (!running && active) {
    card.problem = { title: installed ? "The proxy isn’t running." : "The proxy isn’t installed.", text: "Agents that switch to it at their next restart get no internet access. Turn the mode off, or get the proxy running first." };
  }
  if (pending.length) {
    const one = pending.length === 1;
    const names = some(pending.map((agent) => agent.name));
    card.waiting = saved === "off"
      ? { title: `${agents(pending.length)} still ${one ? "uses" : "use"} the proxy.`, text: `${one ? "It stops" : "They stop"} at the next restart: ${names}.` }
      : { title: `${agents(pending.length)} ${one ? "hasn’t" : "haven’t"} switched yet.`, text: `${one ? "It keeps its" : "They keep their"} current access until the next restart: ${names}.` };
  }
  return card;
}

// The review before saving: what the change of the mode means for existing
// agents. Each entry is { strong, text, warning }.
export function proxyReview(changes, presetNames = {}) {
  if (!changes) return [];
  const items = [];
  const on = changes.switchOn || [];
  const off = changes.switchOff || [];
  const names = (list) => some(list.map((agent) => agent.name));
  if (on.length) items.push({ strong: `${agents(on.length)} will use the proxy.`, text: `${on.length === 1 ? "It switches at its" : "Each one switches at its"} next restart, and keeps its current access until then.` });
  if (off.length) items.push({ strong: `${agents(off.length)} will stop using the proxy.`, text: `${off.length === 1 ? "It switches at its" : "Each one switches at its"} next restart, and keeps its current access until then.` });
  const ignored = changes.presetsNotApplied || [];
  if (ignored.length) {
    items.push({ strong: "Presets that stop applying:", text: `${ignored.map((entry) => `“${presetNames[entry.preset] || entry.preset}” for ${agents(entry.agents)}`).join(", ")}. They stay on the agents, and apply again if you turn Required off.` });
  }
  // One warning per model address and fix.
  const groups = new Map();
  for (const agent of changes.modelUnreachable || []) {
    const key = JSON.stringify([agent.url, !!agent.needsNoProxy]);
    groups.set(key, [...(groups.get(key) || []), agent]);
  }
  for (const list of groups.values()) {
    const one = list.length === 1;
    const fix = list[0].needsNoProxy ? `Add the name to “Skip the proxy for” of ${one ? "the agent or its" : "the agents or their"} preset` : "Add a preset that opens it";
    items.push({ warning: true, strong: `${agents(list.length)} may lose ${one ? "its" : "their"} model.`, text: `${names(list)} ${one ? "uses" : "use"} ${list[0].url}, which the proxy refuses. ${fix} before you restart ${one ? "it" : "them"}.` });
  }
  const cut = changes.noInternet || [];
  if (cut.length) {
    const one = cut.length === 1;
    items.push({ warning: true, strong: `${agents(cut.length)} will have no internet access.`, text: `${names(cut)} ${one ? "has" : "have"} no preset that opens the internet. Add one before you restart ${one ? "it" : "them"}.` });
  }
  return items;
}
