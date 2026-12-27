import { parseToolList } from "./toolList.js";

export function normalizeToolboxImage(image) {
  return {
    ...image,
    name: image.name.trim(),
    repository: image.repository.trim(),
    tag: image.tag.trim(),
    description: (image.description ?? image.comment ?? "").trim(),
    pullCredential: image.pullCredential || "",
    isDefault: !!image.isDefault,
    tools: Array.isArray(image.tools) ? image.tools : parseToolList(image.tools || ""),
  };
}

export function validateToolboxImages(images) {
  const names = new Set();
  let defaults = 0;
  for (const [index, raw] of images.entries()) {
    const image = normalizeToolboxImage(raw);
    if (!image.name) return `Image ${index + 1}: name is required`;
    if (!image.repository) return `Image "${image.name}": repository is required`;
    if (!image.tag) return `Image "${image.name}": tag is required`;
    if (names.has(image.name)) return `Duplicate image name "${image.name}"`;
    names.add(image.name);
    if (image.isDefault) defaults++;
    if (image.tools.some((tool) => !tool.trim() || tool.includes("/") || /\s/.test(tool))) {
      return `Image "${image.name}": tools must be single names without spaces or slashes`;
    }
  }
  if (images.length && defaults !== 1) return "Choose exactly one default image";
  return "";
}

export function addToolboxImage(images, image) {
  const next = [...images, normalizeToolboxImage({ ...image, isDefault: images.length === 0 })];
  return images.some((entry) => entry.isDefault) ? next.map((entry, index) => ({ ...entry, isDefault: index === next.length - 1 ? false : entry.isDefault })) : next;
}

// replaceToolboxImageByID finds the entry by its stable ID and replaces it.
// Returns the updated list, or null if the ID was not found (the entry was
// deleted by another tab).
export function replaceToolboxImageByID(images, id, image) {
  const index = images.findIndex((entry) => entry.id === id);
  if (index === -1) return null;
  return images.map((entry, current) => current === index
    ? normalizeToolboxImage({ ...entry, ...image, isDefault: entry.isDefault })
    : entry);
}

// setDefaultToolboxImageByID finds the entry by ID and makes it the default.
// Returns the updated list, or null if the ID was not found.
export function setDefaultToolboxImageByID(images, id) {
  const index = images.findIndex((entry) => entry.id === id);
  if (index === -1) return null;
  return images.map((entry) => ({ ...entry, isDefault: entry.id === id }));
}

// deleteToolboxImageByID removes the entry with the given ID.
// Returns the updated list, or null if the ID was not found.
export function deleteToolboxImageByID(images, id) {
  const index = images.findIndex((entry) => entry.id === id);
  if (index === -1) return null;
  const wasDefault = !!images[index]?.isDefault;
  const next = images.filter((entry) => entry.id !== id);
  if (wasDefault && next.length) next[0] = { ...next[0], isDefault: true };
  return next;
}

// Legacy index-based functions kept for backward compatibility in tests.
export function replaceToolboxImage(images, index, image) {
  return images.map((entry, current) => current === index
    ? normalizeToolboxImage({ ...entry, ...image, isDefault: entry.isDefault })
    : entry);
}

export function setDefaultToolboxImage(images, index) {
  return images.map((image, current) => ({ ...image, isDefault: current === index }));
}

export function deleteToolboxImage(images, index) {
  const wasDefault = !!images[index]?.isDefault;
  const next = images.filter((_, current) => current !== index);
  if (wasDefault && next.length) next[0] = { ...next[0], isDefault: true };
  return next;
}

// toolboxImagePayload keeps only the fields PUT /api/settings/harness-tool-images
// accepts: the server rejects unknown fields (DisallowUnknownFields), and the
// edit form carries UI-only state such as toolsText.
export function toolboxImagePayload(image) {
  const normalized = normalizeToolboxImage(image);
  const payload = {
    ...(normalized.id ? { id: normalized.id } : {}),
    name: normalized.name,
    repository: normalized.repository,
    tag: normalized.tag,
    description: normalized.description,
    pullCredential: normalized.pullCredential,
    isDefault: normalized.isDefault,
    tools: normalized.tools,
  };
  if (normalized.sourceBuild) payload.sourceBuild = normalized.sourceBuild;
  return payload;
}
