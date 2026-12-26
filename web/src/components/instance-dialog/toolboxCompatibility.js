export function missingToolReason(capability, toolboxImage) {
  const required = capability?.requires?.tools || [];
  const provided = toolboxImage?.tools || [];
  if (!required.length || !provided.length) return "";
  const missing = required.filter((tool) => !provided.includes(tool));
  if (!missing.length) return "";
  return `Needs ${missing.join(", ")}; the ${toolboxImage.name} toolbox image does not include them`;
}

export function missingToolSummary(selected, catalog, toolboxImage) {
  return Object.keys(selected || {}).map((id) => {
    const capability = catalog.find((item) => item.id === id);
    const reason = capability && missingToolReason(capability, toolboxImage);
    return reason ? `${capability.displayName || id}: ${reason}` : "";
  }).filter(Boolean).join("; ");
}
