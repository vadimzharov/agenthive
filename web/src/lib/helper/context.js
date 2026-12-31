import { HELPER_PLACES } from "../docsLinks.js";

const DIALOG_COMMON = ["dialog", "agentType", "mode", "stepsNeedingFix", "message"];
const DIALOG_FIELDS = {
  agent: ["modelReach", "agentImageChanged", "cpuMemory", "volumeSizes", "volumeRetention", "runtimeClass", "instructionsFilled"],
  repositories: ["repositoryCount", "toolboxEnabled"],
  capabilities: ["enabledCapabilities", "toolboxImageLabel", "missingTools"],
  skills: ["skillCount", "missingSkills"],
  credentials: ["sshKeyAttached", "envEntryCount", "fileEntryCount", "registryEntryCount", "missingRequiredKeys"],
  network: ["agentPreset", "buildPreset", "childPreset"],
  review: ["reviewSummary"],
  parameters: ["parameterKinds"],
};

function valueText(value) {
  if (value == null) return "";
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  if (Array.isArray(value)) return value.filter((item) => ["string", "number", "boolean"].includes(typeof item)).join(", ");
  return "";
}

function safeMessage(source) {
  if (!valueText(source.message)) return "";
  if (source.errorKind === "opencode-json") return "opencode.json isn't valid JSON";
  if (source.errorKind === "environment-line") return "An environment line isn't valid";
  return valueText(source.message);
}

function safePageMessage(value) {
  const message = valueText(value).trim();
  if (!message || message.length > 1200) return "";
  if (/https?:\/\/|ssh:\/\/|\b(?:[\w-]+\.)+[a-z]{2,}\b|\b\d{1,3}(?:\.\d{1,3}){3}\b|\b(?:token|secret|password|api[-_ ]?key|credential|private key|authorization)\b|\b(?:bearer|basic)\s+\S+/i.test(message)) return "";
  return message;
}

function safeCount(value) {
  const number = Number(value);
  return Number.isSafeInteger(number) && number >= 0 ? String(number) : "";
}

function safeChoice(value, choices) {
  const choice = valueText(value);
  return choices.includes(choice) ? choice : "";
}

// Admins can add agent types, capabilities and presets, so these have no
// closed list: only text in the form of an identifier is sent.
function safeAgentPageIdentifier(value) {
  return typeof value === "string" && /^[a-z0-9][a-z0-9-]{0,62}$/.test(value) ? value : "";
}

function safeAgentPageIdentifiers(value) {
  if (!Array.isArray(value)) return "[]";
  const identifiers = value.filter(safeAgentPageIdentifier).slice(0, 64);
  return JSON.stringify([...new Set(identifiers)]);
}

function pick(source, keys) {
  const result = {};
  for (const key of keys) {
    const value = key === "message" ? safeMessage(source) : valueText(source[key]);
    if (value) result[key] = value;
  }
  return result;
}

function dialog(source, step) {
  return pick(source, [...DIALOG_COMMON, ...(DIALOG_FIELDS[step] || [])]);
}

const BUILDERS = {
  "images/recipe-editor": (form) => pick(form, ["recipeName", "dockerfile"]),
  "images/failed-build": (form) => pick(form, ["recipeName", "dockerfile", "error"]),
  "new-agent/agent": (form) => dialog(form, "agent"),
  "new-agent/repositories": (form) => dialog(form, "repositories"),
  "new-agent/capabilities": (form) => dialog(form, "capabilities"),
  "new-agent/skills": (form) => dialog(form, "skills"),
  "new-agent/credentials": (form) => dialog(form, "credentials"),
  "new-agent/network": (form) => dialog(form, "network"),
  "new-agent/review": (form) => dialog(form, "review"),
  "edit-agent/agent": (form) => dialog(form, "agent"),
  "edit-agent/repositories": (form) => dialog(form, "repositories"),
  "edit-agent/capabilities": (form) => dialog(form, "capabilities"),
  "edit-agent/skills": (form) => dialog(form, "skills"),
  "edit-agent/credentials": (form) => dialog(form, "credentials"),
  "edit-agent/network": (form) => dialog(form, "network"),
  "edit-agent/review": (form) => dialog(form, "review"),
  "template/parameters": (form) => dialog(form, "parameters"),
  "template/agent": (form) => dialog(form, "agent"),
  "template/repositories": (form) => dialog(form, "repositories"),
  "template/capabilities": (form) => dialog(form, "capabilities"),
  "template/skills": (form) => dialog(form, "skills"),
  "template/credentials": (form) => pick(form, ["dialog", "agentType", "mode", "stepsNeedingFix", "message", "sshKeyAttached", "envEntryCount", "fileEntryCount", "registryEntryCount"]),
  "template/network": (form) => dialog(form, "network"),
  "template/review": (form) => dialog(form, "review"),
  "new-agent/from-template": (form) => dialog(form, "agent"),
  "harness/list": (form) => pick(form, ["tab"]),
  "harness/capability": (form) => pick(form, ["name", "origin", "description", "tab", "status", "agentCount", "settings", "capabilityDocs"]),
  "credentials/form": (form) => pick(form, ["kind", "operation", "message"]),
  "network/page": (form) => pick(form, ["ingressMode", "ingressPeerCount", "egressMode", "ciliumFound", "signInOff", "presets", "message"]),
  "network/preset-editor": (form) => pick(form, ["presetName", "attachMode", "rules", "hostnames", "message"]),
  "agent/failed": (form) => pick(form, ["agentType", "mode", "toolsDeliveryMode", "phase", "failedStep", "error", "hint", "logs"]),
  "agent/page": (form) => ({
    agentType: safeAgentPageIdentifier(form.agentType),
    mode: safeChoice(form.mode, ["persistent", "task"]),
    toolsDeliveryMode: safeChoice(form.toolsDeliveryMode, ["copy", "image-volume"]),
    state: safeChoice(form.state, ["provisioning", "running", "degraded", "deleting", "updating", "stopping", "stopped", "starting", "backing-up", "restoring", "not-deployed", "unknown", "succeeded", "failed", "on-hold"]),
    tab: safeChoice(form.tab, ["output", "workspace", "status", "metrics", "network", "tasks", "terminal", "shell", "files", "browser", "ide", "extension"]),
    capabilities: safeAgentPageIdentifiers(form.capabilities),
    isChild: form.isChild === true ? "yes" : form.isChild === false ? "no" : "",
    networkMode: safeChoice(form.networkMode, ["open", "restricted"]),
    networkPresets: form.networkMode === "open" || form.networkMode === "restricted" ? safeAgentPageIdentifiers(form.networkPresets) : "",
    editAvailable: form.editAvailable === true ? "yes" : form.editAvailable === false ? "no" : "",
    restoreOnHold: form.restoreOnHold === true ? "yes" : form.restoreOnHold === false ? "no" : "",
  }),
  "agents/list": (form) => ({ agentCount: safeCount(form.agentCount), message: safePageMessage(form.message) }),
  "templates/list": (form) => ({ templateCount: safeCount(form.templateCount), message: safePageMessage(form.message) }),
  "repositories/list": (form) => ({ repositoryCount: safeCount(form.repositoryCount), message: safePageMessage(form.message) }),
  "saved-configs/list": (form) => ({ configCount: safeCount(form.configCount), message: safePageMessage(form.message) }),
  "webhooks/list": (form) => ({ webhookCount: safeCount(form.webhookCount), message: safePageMessage(form.message) }),
  "api-keys/list": (form) => ({ entryCount: safeCount(form.entryCount), message: safePageMessage(form.message) }),
  "credentials/list": (form) => ({ entryCount: safeCount(form.entryCount), message: safePageMessage(form.message) }),
  "images/page": (form) => ({ tab: safeChoice(form.tab, ["Recipes", "Builds", "Build target"]), recipeCount: safeCount(form.recipeCount), buildCount: safeCount(form.buildCount), message: safePageMessage(form.message) }),
  "settings/page": (form) => ({ group: safeChoice(form.group, ["defaults", "storage", "routing", "policy", "users", "sandbox-permissions", "ask-helper", "backup", "status"]), message: safePageMessage(form.message) }),
  "settings/chat": (form) => ({ group: safeChoice(form.group, ["chat"]), chatState: safeChoice(form.chatState, ["on", "off", "unavailable"]), telegramBot: safeChoice(form.telegramBot, ["configured", "not configured", "unknown", "starting", "connected", "error"]) }),
  "chat/page": (form) => ({ chatState: safeChoice(form.chatState, ["on", "off", "unavailable"]), telegramBot: safeChoice(form.telegramBot, ["configured", "not configured", "unknown"]), telegramAccount: safeChoice(form.telegramAccount, ["linked", "not linked", "blocked", "unknown"]), openQuestions: safeCount(form.openQuestions), agentsWithChat: safeCount(form.agentsWithChat), agentCount: safeCount(form.agentCount) }),
  "teams/list": (form) => ({ teamCount: safeCount(form.teamCount), agentCount: safeCount(form.agentCount), message: safePageMessage(form.message) }),
};

export function buildHelperPlaceValues(placeID, form = {}) {
  const builder = BUILDERS[placeID];
  if (!builder || !HELPER_PLACES[placeID]) throw new Error("Unknown helper place");
  return builder(form);
}

export function agentPageNetworkHelperValues(network) {
  const effectivePresets = Array.isArray(network?.effectivePresets) ? network.effectivePresets : [];
  return {
    networkMode: network?.mode,
    networkPresets: effectivePresets.map((preset) => preset?.name).filter((name) => typeof name === "string"),
  };
}
