// Defaults applied only when a capability is newly attached.
export function initialCapabilitySettings(capability, domain) {
  const values = {};
  if (!domain) return values;
  for (const setting of capability?.settings || []) {
    if (setting.type === "surface" && setting.defaultExternal === true) {
      values[setting.key] = { external: true };
    }
  }
  return values;
}
