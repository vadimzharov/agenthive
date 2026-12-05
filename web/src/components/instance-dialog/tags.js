// Keep this list aligned with ReservedTagKeys in internal/instances/tags.go.
const reserved = new Set(["type", "mode", "owner", "cap", "parent", "toolbox"]);
const part = /^[a-z0-9](?:[a-z0-9._-]{0,61}[a-z0-9])?$/;
const invalid = (tag) => `tag ${JSON.stringify(tag)} is invalid; use a plain tag or key:value with 1-63 lowercase letters, digits, '-', '_' or '.' and alphanumeric ends`;

export function normalizeUserTags(text) {
  const tags = [...new Set(text.split(/[\n,]/).map((tag) => tag.trim().toLowerCase()).filter(Boolean))].sort();
  if (tags.length > 20) return { tags, error: "tags must contain at most 20 entries" };
  const keys = new Set();
  for (const tag of tags) {
    const [key, value, ...extra] = tag.split(":");
    if (extra.length || !part.test(key) || (value !== undefined && !part.test(value))) {
      return { tags, error: invalid(tag) };
    }
    if (reserved.has(key)) return { tags, error: `tag key ${JSON.stringify(key)} is reserved` };
    if (keys.has(key)) return { tags, error: `tags may contain only one value for key ${JSON.stringify(key)}` };
    keys.add(key);
  }
  return { tags, error: "" };
}

export function updateTagsDraft(text, onChange) {
  const parsed = normalizeUserTags(text);
  if (!parsed.error) onChange(parsed.tags);
  return parsed;
}

export function tagsChanged(current = [], original = []) {
  const normalize = (tags) => [...new Set(tags)].sort();
  return JSON.stringify(normalize(current)) !== JSON.stringify(normalize(original));
}
