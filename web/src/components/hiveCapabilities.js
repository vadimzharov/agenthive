import { cachedDefinition } from "../lib/agentDefinitions.js";

// Capability indicators shown around each instance in the Hive map. Keep
// this list in registry order so the map layout stays deterministic.
export const CAPABILITIES = [
  {
    key: "toolbox",
    abbr: "TOOLS",
    labelKey: "toolboxLabel",
    label: "toolbox",
    tip: (instance) =>
      `toolbox: on${instance?.spec?.toolsImageRepository ? ` — ${instance.spec.toolsImageRepository}:${instance.spec.toolsImageTag}` : ""}`,
  },
  { key: "buildkit", abbr: "BK", labelKey: "buildkitLabel", label: "buildkitd" },
  { key: "registry", abbr: "REG", labelKey: "registryLabel", label: "registry" },
  { key: "k8s-sandbox", abbr: "SBX", labelKey: "k8sSandboxLabel", label: "k8s-sandbox" },
  { key: "k8s-awareness", abbr: "K8S", labelKey: "k8sAwarenessLabel", label: "k8s-awareness" },
  { key: "code-server", abbr: "IDE", labelKey: "codeServerLabel", label: "code-server" },
  { key: "terminal", abbr: "TTY", labelKey: "terminalLabel", label: "terminal" },
  { key: "browser", abbr: "WEB", labelKey: "browserLabel", label: "browser" },
];

// Terminal is intrinsic to Claude Code and Codex CLI. OpenCode gets its
// terminal only when enabled in the capability map. Every other indicator
// follows the same map-based presence semantics; an empty settings object
// means enabled, while null or an absent entry means disabled.
export function isCapabilityOn(instance, cap) {
  const capabilities = instance?.spec?.capabilities;
  if (cap.key === "terminal" && cachedDefinition(instance?.spec?.agentType)?.interactive?.terminal) return true;
  return capabilities?.[cap.key] != null;
}

export function isToolboxOn(instance) {
  return isCapabilityOn(instance, CAPABILITIES[0]);
}
