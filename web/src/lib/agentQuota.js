export function quotaLabel(quota) {
  if (!quota || quota.limit == null) return "";
  return `${quota.used} / ${quota.limit} agents${quota.limit === 0 ? ": you can't create agents" : ""}`;
}

export function quotaLimitInput(value) {
  return value == null ? "" : String(value);
}
