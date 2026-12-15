export function validateRecipe(name, repository) {
  if (!/^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(name) || name.length > 63)
    return "Name must be a DNS-1123 label (lowercase letters, numbers and hyphens).";
  if (!/^[a-z0-9]+(?:[._-][a-z0-9]+)*$/.test(repository))
    return "Repository must be one lowercase repository path segment.";
  return "";
}

// Mark each current Dockerfile line that differs from its saved counterpart.
export function changedLines(saved, current) {
  const before = saved.split("\n");
  const after = current.split("\n");
  const changed = new Set();
  let start = 0;
  while (start < before.length && start < after.length && before[start] === after[start]) start++;
  let endBefore = before.length - 1,
    endAfter = after.length - 1;
  while (endBefore >= start && endAfter >= start && before[endBefore] === after[endAfter]) {
    endBefore--;
    endAfter--;
  }
  for (let i = start; i <= endAfter; i++) changed.add(i + 1);
  return changed;
}

export function baseToolboxPayload(source, values = {}) {
  if (source === "none") return { source: "" };
  if (source === "catalog") return { source, catalogEntry: values.catalogEntry || "" };
  if (source === "image")
    return {
      source,
      image: values.image || "",
      pullCredential: values.pullCredential || "",
    };
  return { source: "builtin" };
}

export function baseToolboxSourceValue(source) {
  return source === "" ? "none" : source || "builtin";
}
