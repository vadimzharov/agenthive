export function parseToolList(value) {
  return [...new Set(value.split(",").map((tool) => tool.trim()).filter(Boolean))];
}
