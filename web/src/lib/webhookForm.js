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
