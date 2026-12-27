const ALLOWED_TYPES = new Set(["bool", "enum", "resources", "quota"]);

export function helperFleetSettings(schema = [], values = {}) {
  return schema.filter((setting) => ALLOWED_TYPES.has(setting.type)).map((setting) => {
    const value = values[setting.key];
    const name = setting.label || setting.key;
    if (value == null) return "";
    if (["string", "number", "boolean"].includes(typeof value)) return `${name}: ${value}`;
    if (typeof value === "object" && !Array.isArray(value)) {
      const details = Object.entries(value).filter(([, item]) => ["string", "number", "boolean"].includes(typeof item)).map(([key, item]) => `${key} ${item}`).join(", ");
      return details ? `${name}: ${details}` : "";
    }
    return "";
  }).filter(Boolean).join("; ");
}

export function buildHarnessHelperValues(capability, fleetSettingsResponse, tab, agentCount) {
  const result = {
    name: capability?.displayName || capability?.id || "",
    origin: capability?.source || "",
    tab: tab || "",
    status: capability?.definitionStatus?.message || capability?.unavailableReason || "",
    agentCount: Number(agentCount) || 0,
    settings: helperFleetSettings(fleetSettingsResponse?.schema, fleetSettingsResponse?.values),
  };
  if (typeof capability?.docs === "string" && capability.docs.startsWith("/docs/")) result.capabilityDocs = capability.docs;
  if (capability?.description) {
    result.description = capability.description;
  } else if (capability?.summary) {
    result.description = capability.summary;
  }
  return result;
}
