// All words of the network diagram. The server decides every state; this file
// only says what it means. Unknown values get a neutral text.

const NAMES = {
  in: { agenthive: "AgentHive", public: "Public hostnames", agents: "Other agents", cluster: "Other apps in the cluster" },
  out: {
    internet: "Internet", "internet-direct": "Internet, around the proxy", private: "Private network", metadata: "Cloud metadata service", cluster: "Other apps in the cluster",
    own: "Its own services", kubernetes: "Kubernetes API", agenthive: "AgentHive API", dns: "DNS (name lookups)",
  },
};

const ABOUT = {
  in: {
    agenthive: "AgentHive shows the agent’s terminal, browser and other pages through this connection.",
    public: "Your ingress controller or gateway sends public hostname traffic here. For a surface protected by AgentHive sign-in, AgentHive then proxies the request to the agent.",
    agents: "Pods of other agents in this cluster.",
    cluster: "Any other pod in this cluster.",
  },
  out: {
    internet: "Websites, GitHub, package registries and LLM providers.",
    "internet-direct": "Connections that go around the proxy, directly to the internet.",
    private: "Addresses in private ranges, such as an office network, a NAS or an internal Git server.",
    metadata: "169.254.169.254, where cloud providers hand out a node’s credentials.",
    cluster: "Services of other apps in this cluster, and other agents.",
    own: "The agent’s own namespace, and its build service, registry and sandbox if it has them.",
    kubernetes: "The API of this cluster. What the agent may do there depends on its permissions.",
    agenthive: "The AgentHive API, for creating and managing other agents.",
    dns: "The cluster’s DNS service, which turns host names into addresses.",
  },
};

const NEEDED = ["own", "kubernetes", "agenthive", "dns"];

// Diagram line ordering (in diagramWords.js for the isShown export).
const STATES = { allowed: "Allowed", partly: "Partly allowed", blocked: "Blocked", problem: "Not reachable", ownerCanAdd: "Owner can add" };

// Reasons with their own text. "policy" and "presets" are explained by the state.
export const REASONS = {
  open: "No rule limits it.",
  policy: "", presets: "", "optional-preset": "", "ingress-peers": "",
  "private-ranges": "An allowed address range covers the addresses of the cluster’s pods.",
  "pod-cidr": "An allowed address range covers addresses of the cluster’s pods.",
  "cilium-entity": "Cilium recognizes the API server, whatever its address is.",
  "build-ingress": "Only the agent itself can use its build service.",
  buildkit: "The agent sends its image builds here.",
  "no-ports": "Nothing here accepts connections.",
  "no-ingress-peer": "Ingress is restricted, but no ingress peer is set, so public hostnames stop answering.",
  proxy: "The agent uses the egress proxy for web traffic and Git.",
  "proxy-down": "The egress proxy isn’t running.",
  "around-proxy": "A preset opens the internet directly, bypassing the proxy.",
};

const list = (items, word) => items.length < 2 ? items.join("") : `${items.slice(0, -1).join(", ")} ${word} ${items.at(-1)}`;
const quoted = (names, presetNames, word) => list(names.map((name) => `“${presetNames[name] || name}”`), word);

export const lineName = (side, id, reason) => reason === "buildkit" ? "Its agent" : NAMES[side]?.[id] || "Other connection";
export const stateText = (state) => STATES[state] || "Unknown";

// The "was …" label for a line whose state changed between saved and preview.
// Uses the line's via to distinguish proxy from direct.
export function savedStateLabel(state, via) {
  if (via === "proxy") return "through the proxy";
  if (state === "allowed") return "direct";
  if (state === "partly") return "partly";
  if (state === "blocked" || state === "ownerCanAdd" || state === "problem") return "blocked";
  return stateText(state).toLowerCase();
}

export function isLineChanged(state, via, savedState, savedVia) {
  return state !== savedState || !!via !== !!savedVia;
}
export const isShown = (side, id) => side === "out" || Object.hasOwn(NAMES.in, id);
export const isInternetDirect = (id) => id === "internet-direct";

export function placeText(place) {
  const labels = [...(place.namespaceLabels || []).map((label) => `namespaces with ${label}`), ...(place.podLabels || []).map((label) => `pods with ${label}`)];
  const base = place.namespace ? `namespace ${place.namespace}` : place.kind === "namespace" ? `namespace ${place.value}` : labels.length ? "" : place.value;
  const except = place.except?.length ? `except ${place.except.length} ${place.except.length === 1 ? "range" : "ranges"}` : "";
  const ports = place.ports?.length ? `${place.ports.length === 1 ? "port" : "ports"} ${place.ports.map((port) => port.replace(/^TCP (?=\d)/, "")).join(", ")}` : "";
  return [base, ...labels, except, ports].filter(Boolean).join(", ");
}

export function lineDetail(side, line, presetNames = {}) {
  if (line.state === "ownerCanAdd") return line.canAdd?.length ? `Owner can add ${quoted(line.canAdd, presetNames, "or")}` : STATES.ownerCanAdd;
  if (line.state === "partly") {
    const places = (line.places || []).map(placeText);
    if (!places.length) return STATES.partly;
    const shown = places.slice(0, 2).join("; ") + (places.length > 2 ? ` and ${places.length - 2} more` : "");
    return side === "in" ? `Only from ${shown}` : `Only ${shown}`;
  }
  if (line.state === "allowed" && side === "out" && NEEDED.includes(line.id) && line.reason !== "open") return "Always allowed";
  if (line.via === "proxy") return "Through the proxy";
  return stateText(line.state);
}

// Why the line has its state.
export function lineExplanation(side, line, presetNames = {}) {
  const special = REASONS[line.reason] || "";
  const presets = line.presets?.length ? quoted(line.presets, presetNames, "and") : "";
  let why = "";
  if (line.state === "allowed") {
    if (special) why = special;
    else if (side === "out" && NEEDED.includes(line.id) && line.reason !== "open") why = "Always open: the agent or one of its capabilities needs it.";
    else if (presets) why = `Opened by ${presets}.`;
  } else if (line.state === "partly") why = `${presets ? `Only what ${presets} ${line.presets.length === 1 ? "lists" : "list"} is open.` : "Only the listed places are open."} Everything else here is blocked.`;
  else if (line.state === "ownerCanAdd") why = "Blocked, until the agent’s owner adds one of these presets.";
  else if (line.state === "problem") {
    if (line.reason === "proxy-down") why = "The egress proxy isn’t running. Agents that use the proxy have no internet access until it runs again.";
    else if (line.reason === "around-proxy") why = `Open because of ${presets}. Those connections aren’t logged, and programs that ignore the proxy settings use them.`;
    else why = special || "This connection doesn’t work with the current rules.";
  } else if (line.state === "blocked") why = special || (side === "in" ? "No rule lets it in." : "No egress preset of the agent opens it.");
  else why = "This AgentHive version doesn\u2019t explain this state.";
  return [why, line.reason === "buildkit" ? "" : ABOUT[side]?.[line.id]].filter(Boolean).join(" ");
}

export function howToChange(side, line) {
  if (["build-ingress", "buildkit", "no-ports"].includes(line.reason)) return "";
  if (line.reason === "proxy-down") return "Check the agenthive-egress-proxy pods.";
  if (line.reason === "around-proxy") return "To close it, remove the preset.";
  if (side === "in") {
    if (line.id === "agenthive") return "";
    if (line.state === "problem") return "Add the namespace of your ingress controller or gateway to the ingress peers on the Network page.";
    return line.reason === "open" ? "To limit it, an admin sets Ingress to Restricted on the Network page." : "To change it, an admin edits the ingress peers on the Network page.";
  }
  if (line.state === "allowed" && line.reason === "open") return "To limit it, an admin sets Agent egress to Restricted on the Network page.";
  if (NEEDED.includes(line.id)) return "";
  if (line.state === "allowed" || line.state === "partly") return "To change it, edit the agent’s egress presets. Presets marked Required can only be changed by an admin.";
  if (line.state === "ownerCanAdd") return "To add one, choose Edit presets on the agent’s Network tab.";
  return "To open it, add an egress preset that allows it. Admins create presets on the Network page.";
}

export function summarySentence(diagram, subject = "This agent") {
  const labels = { internet: "the internet", private: "your private network", cluster: "other apps in the cluster" };
  const allOut = diagram?.out || [];
  const lines = Object.keys(labels).map((id) => allOut.find((line) => line.id === id)).filter(Boolean);
  const partly = { internet: "parts of the internet", private: "parts of your private network", cluster: "some other apps in the cluster" };
  const names = (states) => lines.filter((line) => states.includes(line.state)).map((line) => labels[line.id]);
  const open = names(["allowed"]);
  const some = lines.filter((line) => line.state === "partly").map((line) => partly[line.id]);
  const closed = names(["blocked", "ownerCanAdd", "problem"]);
  let sentence = "";
  if (open.length + some.length + closed.length < 3) sentence = `Select a line to see where ${subject.charAt(0).toLowerCase()}${subject.slice(1)} can connect.`;
  else if (open.length === 3) sentence = `${subject} can connect anywhere the cluster allows.`;
  else if (closed.length === 3) sentence = `${subject} can’t reach ${list(closed, "or")}.`;
  else {
    const reach = [open.length ? list(open, "and") : "", some.length ? `${open.length ? "" : "only "}${list(some, "and")}` : ""].filter(Boolean).join(" and ");
    sentence = `${subject} can reach ${reach}${closed.length ? `, but not ${list(closed, "or")}` : ""}.`;
  }
  // Proxy-specific summary adjustments
  const internetLine = allOut.find((line) => line.id === "internet");
  const aroundLine = allOut.find((line) => line.id === "internet-direct");
  if (internetLine?.via === "proxy") {
    // Build the proxy text before assembling the sentence, so the words
    // fit naturally.
    if (internetLine.state === "problem") {
      // Proxy isn’t running — agent can’t reach the internet
      if (sentence.includes("can’t reach the internet")) {
        sentence = sentence.replace("can’t reach the internet", "can’t reach any public host, because the proxy isn’t running");
      }
    } else {
      // Agent reaches public hosts through the proxy
      if (sentence.includes("can reach the internet")) {
        sentence = sentence.replace("can reach the internet", "can reach any public host through the proxy");
      } else if (sentence.includes("parts of the internet")) {
        sentence = sentence.replace("parts of the internet", "some public hosts through the proxy");
      }
    }
  }
  // "It can also go around the proxy" when there’s an internet-direct line
  if (aroundLine) {
    sentence += ` It can also go around the proxy.`;
  }
  const broken = diagram?.in?.some((line) => line.id === "public" && line.state === "problem");
  return broken ? `${sentence} Public hostnames stop answering.` : sentence;
}
