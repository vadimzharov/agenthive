const sorted = (values = []) => [...new Set(values || [])].sort();

export function proxySettingsChanged(form, spec = {}) {
  return form.egressProxy !== (spec.egressProxy === true) || JSON.stringify(sorted(form.noProxy)) !== JSON.stringify(sorted(spec.noProxy));
}

export function egressProxyPayload({ mode, restricted = false, proxyOn, noProxy = [], presets = [], original = {}, forCreate = false }) {
  if (mode === "off") {
    if (restricted && (forCreate || JSON.stringify(sorted(presets)) !== JSON.stringify(sorted(original.egressPresets)))) return { egressPresets: sorted(presets) };
    return {};
  }
  const payload = {};
  if (forCreate || proxyOn !== (original.egressProxy === true)) payload.egressProxy = proxyOn === true;
  if (forCreate || JSON.stringify(sorted(noProxy)) !== JSON.stringify(sorted(original.noProxy))) payload.noProxy = sorted(noProxy);
  if (restricted || proxyOn || (!forCreate && original.egressProxy === true)) {
    if (forCreate || JSON.stringify(sorted(presets)) !== JSON.stringify(sorted(original.egressPresets))) payload.egressPresets = sorted(presets);
  }
  return payload;
}
