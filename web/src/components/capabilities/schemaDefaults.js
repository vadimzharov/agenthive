export function defaultValue(setting) {
  if (setting.default === undefined || setting.default === null) return undefined;
  if (typeof setting.default === "string") {
    try {
      return JSON.parse(setting.default);
    } catch {
      return setting.default;
    }
  }
  return setting.default;
}

export function settingValue(setting, values = {}, showDefaults = false) {
  return values[setting.key] ?? (showDefaults ? defaultValue(setting) : undefined);
}
