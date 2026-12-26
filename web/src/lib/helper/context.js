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
  "harness/list": (form) => pick(form, ["tab"]),
  "harness/capability": (form) => pick(form, ["name", "origin", "description", "tab", "status", "agentCount", "settings", "capabilityDocs"]),
  "credentials/form": (form) => pick(form, ["kind", "operation", "message"]),
  "network/page": (form) => pick(form, ["ingressMode", "ingressPeerCount", "egressMode", "ciliumFound", "signInOff", "presets", "message"]),
  "network/preset-editor": (form) => pick(form, ["presetName", "attachMode", "rules", "hostnames", "message"]),
  "agent/failed": (form) => pick(form, ["agentType", "mode", "phase", "failedStep", "error", "hint", "logs"]),
};

export function buildHelperPlaceValues(placeID, form = {}) {
  const builder = BUILDERS[placeID];
  if (!builder || !HELPER_PLACES[placeID]) throw new Error("Unknown helper place");
  return builder(form);
}
