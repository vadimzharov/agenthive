export const MAX_CUSTOM_POD_LABELS = 20;

const RESERVED_NAMES = new Set(["app", "job-name", "controller-uid", "controller-revision-hash"]);
const RESERVED_DOMAINS = ["agenthive.io", "tag.agenthive.io", "kubernetes.io", "k8s.io"];
const NAME_PART = /^[A-Za-z0-9](?:[-A-Za-z0-9_.]*[A-Za-z0-9])?$/;
const DNS_PART = /^[a-z0-9](?:[-a-z0-9]*[a-z0-9])?$/;
const VALUE = /^(?:[A-Za-z0-9](?:[-A-Za-z0-9_.]*[A-Za-z0-9])?)?$/;

export function customPodLabelRows(labels = {}) {
  return Object.entries(labels || {}).map(([key, value]) => ({ key, value }));
}

export function customPodLabelsPayload(enabled, rows = []) {
  if (!enabled) return {};
  const labels = {};
  for (const row of rows) {
    const key = (row?.key || "").trim();
    if (key) labels[key] = row?.value ?? "";
  }
  return { labels };
}

function keyError(key) {
  if (RESERVED_NAMES.has(key)) return "Reserved by Kubernetes or AgentHive";
  const parts = key.split("/");
  if (parts.length > 2) return "Use a Kubernetes label key";
  const name = parts.at(-1);
  if (!name || name.length > 63 || !NAME_PART.test(name)) return "Name must be 1–63 valid label characters";
  if (parts.length === 2) {
    const prefix = parts[0];
    if (!prefix || prefix.length > 253 || prefix.split(".").some((part) => part.length > 63 || !DNS_PART.test(part))) return "Prefix must be a valid DNS subdomain";
    if (RESERVED_DOMAINS.some((domain) => prefix === domain || prefix.endsWith(`.${domain}`))) return `Reserved domain: ${RESERVED_DOMAINS.find((domain) => prefix === domain || prefix.endsWith(`.${domain}`))}`;
  }
  return "";
}

function rowError(row, index, rows) {
  const key = (row?.key || "").trim();
  const value = row?.value ?? "";
  if (!key && !value) return "";
  if (!key) return "Key is required";
  const invalidKey = keyError(key);
  if (invalidKey) return invalidKey;
  if (rows.some((other, otherIndex) => otherIndex !== index && (other?.key || "").trim() === key)) return "Duplicate key";
  if (value.length > 63 || !VALUE.test(value)) return "Value must be empty or use up to 63 valid label characters";
  return "";
}

export function customPodLabelErrors(rows = []) {
  if (rows.length > MAX_CUSTOM_POD_LABELS) return rows.map((_, index) => index === MAX_CUSTOM_POD_LABELS ? `Use at most ${MAX_CUSTOM_POD_LABELS} labels` : "");
  return rows.map((row, index) => rowError(row, index, rows));
}

export function validateCustomPodLabelRows(rows = []) {
  return customPodLabelErrors(rows).find(Boolean) || "";
}

export function customPodLabelsChanged(rows = [], labels = {}) {
  const next = customPodLabelsPayload(true, rows).labels;
  const current = Object.fromEntries(Object.entries(labels || {}).sort(([a], [b]) => a.localeCompare(b)));
  return JSON.stringify(Object.fromEntries(Object.entries(next).sort(([a], [b]) => a.localeCompare(b)))) !== JSON.stringify(current);
}
