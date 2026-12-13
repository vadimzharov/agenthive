import { egressRuleSummary } from "./egressRuleSummary.js";

export function presetCondition(preset) { return (preset.status?.conditions || []).find((condition) => condition.type === "Valid"); }
export function presetIsInvalid(preset) { return presetCondition(preset)?.status === "False"; }
export function presetRuleSummaries(preset) { return (preset.spec?.egress || []).map(egressRuleSummary); }
