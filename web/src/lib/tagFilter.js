export function filterAgents(instances, { tags = [], query = "", runningOnly = false } = {}) {
  const needle = query.trim().toLowerCase();
  return instances.filter((instance) => {
    const available = [...(instance.spec.tags || []), ...(instance.systemTags || [])];
    const tagMatch = tags.length === 0 || tags.some((tag) => available.includes(tag));
    const queryMatch = !needle || instance.spec.name.toLowerCase().includes(needle);
    const runningMatch = !runningOnly || instance.phase === "Running";
    return tagMatch && queryMatch && runningMatch;
  });
}

export function tagCounts(instances) {
  const counts = new Map();
  for (const instance of instances) {
    const tags = new Set([...(instance.spec.tags || []), ...(instance.systemTags || [])]);
    for (const tag of tags) counts.set(tag, (counts.get(tag) || 0) + 1);
  }
  return [...counts].sort(([a], [b]) => a.localeCompare(b));
}

export function readTagState(search, stored) {
  const params = new URLSearchParams(search);
  if (params.has("tag") || params.has("q")) {
    return { tags: params.getAll("tag"), query: params.get("q") || "" };
  }
  try {
    const value = typeof stored === "string" ? JSON.parse(stored) : stored;
    if (value && Array.isArray(value.tags) && typeof value.query === "string") return value;
  } catch {
    // Invalid preference data falls back to an empty filter.
  }
  return { tags: [], query: "" };
}

export function writeTagState(search, state) {
  try {
    localStorage.setItem("agentTagFilters", JSON.stringify(state));
  } catch {
    // Storage may be unavailable in private browsing.
  }
  const params = new URLSearchParams(search);
  params.delete("tag");
  state.tags.forEach((tag) => params.append("tag", tag));
  if (state.query) params.set("q", state.query);
  else params.delete("q");
  return params.toString();
}
