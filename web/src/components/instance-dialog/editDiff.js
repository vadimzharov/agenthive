import { updateCapabilitiesPayload } from "./capabilityPayload.js";
import { customEnvDiff } from "./customEnv.js";

const STEP_LABELS = {
  agent: "Agent",
  repositories: "Repositories",
  capabilities: "Capabilities",
  skills: "Skills",
  credentials: "Credentials",
  network: "Network",
};

function same(left, right) {
  return JSON.stringify(left) === JSON.stringify(right);
}

function display(value) {
  if (value === undefined || value === null || value === "") return "—";
  if (typeof value === "boolean") return value ? "On" : "Off";
  if (Array.isArray(value)) return value.length ? value.join(", ") : "None";
  if (typeof value === "object") return JSON.stringify(value);
  return String(value);
}

function capabilitySettingLabel(capability, path) {
  const [root, ...nested] = path;
  const schema = (capability?.settings || []).find((setting) => setting.key === root);
  const labels = [schema?.label || (root === "permissionSets" ? "Sandbox permissions" : root), ...nested.map((part) => part === "external" ? "External URL" : part === "password" ? "Password" : part[0]?.toUpperCase() + part.slice(1))];
  return labels.join(" · ");
}

function collectCapabilitySettings(before, after, path, output, capability) {
  const keys = new Set([...Object.keys(before || {}), ...Object.keys(after || {})]);
  for (const key of keys) {
    if (key === "passwordSet") continue;
    const oldValue = before?.[key];
    const newValue = after?.[key];
    if (key === "password") {
      if (typeof newValue === "string" && newValue.length > 0) {
        output.push({ label: capabilitySettingLabel(capability, [...path, key]), before: "—", after: "password changed" });
      }
      continue;
    }
    if (newValue && typeof newValue === "object" && !Array.isArray(newValue) && oldValue && typeof oldValue === "object" && !Array.isArray(oldValue)) {
      collectCapabilitySettings(oldValue, newValue, [...path, key], output, capability);
      continue;
    }
    if (!same(oldValue, newValue)) {
      output.push({ label: capabilitySettingLabel(capability, [...path, key]), before: display(oldValue), after: display(newValue) });
    }
  }
}

export function buildEditDiffRows({ baseline = {}, current = {}, labels = {}, capabilityCatalog = [] }) {
  const rows = [];
  for (const step of Object.keys(STEP_LABELS)) {
    if (step === "capabilities") continue;
    const previous = baseline[step] || {};
    const next = current[step] || {};
    const fieldLabels = labels[step] || {};
    if (step === "credentials") {
      for (const change of customEnvDiff(previous.customEnv || [], next.customEnv || [])) {
        rows.push({ step, stepLabel: STEP_LABELS[step], label: `Environment variable · ${change.name}`, before: change.kind === "added" ? undefined : change.kind === "removed" ? change.name : "Set", after: change.kind === "removed" ? "Removed" : change.kind === "added" ? "Added" : "Changed", kind: change.kind });
      }
    }
    for (const key of new Set([...Object.keys(previous), ...Object.keys(next)])) {
      if (step === "credentials" && key === "customEnv") continue;
      const oldValue = previous[key];
      const newValue = next[key];
      if (/password/i.test(key)) {
        if (typeof newValue === "string" && newValue.length > 0) {
          rows.push({ step, stepLabel: STEP_LABELS[step], label: fieldLabels[key] || key, before: "—", after: "password changed" });
        }
      } else if (!same(oldValue, newValue)) {
        rows.push({ step, stepLabel: STEP_LABELS[step], label: fieldLabels[key] || key, before: display(oldValue), after: display(newValue) });
      }
    }
  }

  const capabilityChanges = updateCapabilitiesPayload(baseline.capabilities, current.capabilities, current.agentType);
  const catalogById = new Map(capabilityCatalog.map((capability) => [capability.id, capability]));
  for (const [id, change] of Object.entries(capabilityChanges)) {
    const capability = catalogById.get(id);
    const name = capability?.displayName || id;
    if (change === null) {
      rows.push({ step: "capabilities", stepLabel: STEP_LABELS.capabilities, label: name, after: "Removed", kind: "removed" });
    } else if (!Object.hasOwn(baseline.capabilities || {}, id)) {
      rows.push({ step: "capabilities", stepLabel: STEP_LABELS.capabilities, label: name, after: "Added", kind: "added" });
    } else {
      const settingRows = [];
      collectCapabilitySettings(baseline.capabilities[id], current.capabilities[id], [], settingRows, capability);
      for (const setting of settingRows) {
        rows.push({ step: "capabilities", stepLabel: STEP_LABELS.capabilities, label: `${name} · ${setting.label}`, before: setting.before, after: setting.after, kind: "changed" });
      }
    }
  }
  return rows;
}
