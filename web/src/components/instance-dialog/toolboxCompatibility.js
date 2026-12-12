export function missingToolReason(capability, toolboxImage) {
  const required = capability?.requires?.tools || [];
  const provided = toolboxImage?.tools || [];
  if (!required.length || !provided.length) return "";
  const missing = required.filter((tool) => !provided.includes(tool));
  if (!missing.length) return "";
  return `Needs ${missing.join(", ")}; the ${toolboxImage.name} toolbox image does not include them`;
}
