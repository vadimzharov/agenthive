export function childrenSettings(value = {}) {
  const children = value?.children || {};
  return {
    source: children.source === "templates" ? "templates" : "any",
    templates: Array.isArray(children.templates) ? children.templates : [],
  };
}

export function childrenSettingsPayload(value = {}) {
  const children = childrenSettings(value);
  return { ...value, children };
}
