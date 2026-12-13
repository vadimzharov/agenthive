import { summarizeEgressRules, summarizeHosts } from "./egressRuleSummary.js";

export function presetCondition(preset) { return (preset?.status?.conditions || []).find((condition) => condition.type === "Valid"); }
export function presetIsInvalid(preset) { return presetCondition(preset)?.status === "False"; }
// presetHasHosts returns true when the preset has host-name rules.
export function presetHasHosts(preset) { return (preset.spec?.hosts || []).length > 0; }
export function presetRuleSummaries(preset) {
  return [
    ...summarizeEgressRules(preset.spec?.egress || []),
    ...summarizeHosts(preset.spec?.hosts || []),
  ];
}

// presetUsers lists where a preset is used, for the presets table, following
// the API's usedBy convention (credentials, repositories): `usedBy` (agents),
// `usedByBuildEgress`, `usedByChildrenLists` and `usedBySettings`. Required
// presets apply to every agent.
export function presetUsers(preset = {}) {
  const attach = preset.spec?.attach || preset.attach;
  const parts = [];
  if (attach === "required") parts.push("every agent (required)");
  else if (preset.usedBy?.length) parts.push(preset.usedBy.join(", "));
  const build = preset.usedByBuildEgress || [];
  if (build.length) parts.push(`build egress of ${build.length} agent${build.length === 1 ? "" : "s"}`);
  if (preset.usedByChildrenLists?.length) parts.push(`children list of ${preset.usedByChildrenLists.join(", ")}`);
  (preset.usedBySettings || []).forEach((setting) => parts.push(setting));
  return parts;
}
