export function hubTagsLine(tags = []) {
  return tags.length ? `Tags: ${tags.join(", ")}` : "";
}
