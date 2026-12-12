export function parseToolList(value) {
  return [...new Set(value.split(/[,\n]/).map((tool) => tool.trim()).filter(Boolean))];
}
