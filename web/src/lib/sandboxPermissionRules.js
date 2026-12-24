export function splitPermissionList(value = "") {
  return value.split(",").map((item) => item.trim()).filter(Boolean);
}

export function parsePermissionRule(rule) {
  return {
    apiGroups: splitPermissionList(rule.apiGroups).map((group) => group === "core" ? "" : group),
    resources: splitPermissionList(rule.resources),
    verbs: splitPermissionList(rule.verbs),
    ...(splitPermissionList(rule.resourceNames).length ? { resourceNames: splitPermissionList(rule.resourceNames) } : {}),
  };
}

export function formatPermissionList(values, { core = false, empty = "any" } = {}) {
  if (!values?.length) return empty;
  return values.map((value) => core && value === "" ? "core" : value).join(", ");
}

export function formatPermissionRule(rule) {
  return {
    apiGroups: formatPermissionList(rule.apiGroups, { core: true }),
    resources: formatPermissionList(rule.resources),
    verbs: formatPermissionList(rule.verbs),
    resourceNames: formatPermissionList(rule.resourceNames),
  };
}
