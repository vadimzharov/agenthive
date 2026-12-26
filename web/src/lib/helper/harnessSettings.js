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
