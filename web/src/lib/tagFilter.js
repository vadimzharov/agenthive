export function filterAgents(instances, { tags = [], query = "", runningOnly = false, notDeployedOnly = false } = {}) {
  const needle = query.trim().toLowerCase();

  // Group tags by prefix: cap:, type:, and everything else (including owner:
  // which is handled separately by the owner filter).  Within each group,
  // an agent needs ANY of the selected tags (OR).  Across groups, ALL
  // groups must match (AND).
  const groups = tagGroups(tags);

  return instances.filter((instance) => {
    const available = new Set([...(instance.spec.tags || []), ...(instance.systemTags || [])]);
    const tagMatch = groups.every((group) =>
      group.some((tag) => available.has(tag))
    );
    const queryMatch = !needle || instance.spec.name.toLowerCase().includes(needle);
    const runningMatch = !runningOnly || instance.phase === "Running";
    const notDeployedMatch = !notDeployedOnly || instance.phase === "NotDeployed";
    return tagMatch && queryMatch && runningMatch && notDeployedMatch;
  });
}

// Returns an array of groups.  Tags with the same prefix (cap:, type:, or
// anything else) are in one group.  Empty groups are omitted.
export function tagGroups(tags) {
  const cap = [], type = [], other = [];
  for (const tag of tags) {
    if (tag.startsWith("cap:")) cap.push(tag);
    else if (tag.startsWith("type:")) type.push(tag);
    else other.push(tag);
  }
  const groups = [];
  if (cap.length) groups.push(cap);
  if (type.length) groups.push(type);
  if (other.length) groups.push(other);
  return groups;
}

export function tagCounts(instances) {
  const counts = new Map();
  for (const instance of instances) {
    const tags = new Set([...(instance.spec.tags || []), ...(instance.systemTags || [])]);
    for (const tag of tags) counts.set(tag, (counts.get(tag) || 0) + 1);
  }
  return [...counts].sort(([a], [b]) => a.localeCompare(b));
}

// Categorize a tag by prefix.
export function tagCategory(tag) {
  if (tag.startsWith("cap:")) return "cap";
  if (tag.startsWith("type:")) return "type";
  return "other";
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
