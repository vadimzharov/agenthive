export function webhookToForm(webhook) {
  return {
    spec: {
      name: webhook.name,
      description: webhook.description || "",
      enabled: webhook.enabled,
      auth: webhook.auth,
      filters: webhook.filters || [],
      variables: webhook.variables || {},
      prompt: webhook.prompt,
      repositories: webhook.repositories || [],
      target: webhook.target,
      duplicates: webhook.duplicates,
      maxPerHour: webhook.maxPerHour || 20,
    },
    targetType: webhook.target.template ? "template" : "agent",
    secretMode: webhook.hasSecret ? "generate" : "paste",
  };
}

export function webhookFormToSpec(spec, secretMode, pasteSecret) {
  return {
    ...spec,
    generateSecret: secretMode === "generate",
    ...(secretMode === "paste" && pasteSecret ? { secret: pasteSecret } : {}),
  };
}

export function shouldShowWebhookLoading(isNew, loading) {
  return !isNew && loading;
}

export function shouldRunWebhookPreview(isNew, preset) {
  return !isNew || Boolean(preset);
}

export function addWebhookAuthorFilter(filters, preset, presets) {
  const authorFilter = presets[preset]?.authorFilterIndex;
  const filter = Number.isInteger(authorFilter)
    ? { ...presets[preset].filters[authorFilter], in: [...(presets[preset].filters[authorFilter].in || [])], notIn: [...(presets[preset].filters[authorFilter].notIn || [])] }
    : { path: "sender", in: [], notIn: [] };
  return [...filters, filter];
}

// Variable names are what the prompt's {{name}} placeholders refer to;
// the server accepts the same form (internal/webhooks/variables.go).
export const WEBHOOK_VARIABLE_NAME_RE = /^[A-Za-z][A-Za-z0-9_]*$/;

// nextWebhookVariableName returns var1, var2, ... skipping names in use.
export function nextWebhookVariableName(variables) {
  for (let i = 1; ; i++) {
    const name = `var${i}`;
    if (!Object.prototype.hasOwnProperty.call(variables || {}, name)) return name;
  }
}

// renameWebhookVariable renames a variable, keeps the variables' order and
// rewrites {{oldName}} placeholders in the prompt. It returns { spec } or
// { error } when the new name is invalid or taken.
export function renameWebhookVariable(spec, oldName, newName) {
  const name = (newName || "").trim();
  if (name === oldName) return { spec };
  if (!WEBHOOK_VARIABLE_NAME_RE.test(name)) {
    return { error: "Use a letter first, then letters, digits or underscores." };
  }
  if (Object.prototype.hasOwnProperty.call(spec.variables || {}, name)) {
    return { error: `A variable named ${name} already exists.` };
  }
  const variables = {};
  for (const [key, value] of Object.entries(spec.variables || {})) {
    if (key === oldName) variables[name] = { ...value, name };
    else variables[key] = value;
  }
  const prompt = (spec.prompt || "").split(`{{${oldName}}}`).join(`{{${name}}}`);
  return { spec: { ...spec, variables, prompt } };
}
