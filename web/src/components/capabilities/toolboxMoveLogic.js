export function toolboxMoveSummary(results, notMoved = 0) {
  const moved = (results || []).filter((result) => result.updated).length;
  const skipped = (results || []).filter((result) => result.skipped).length;
  const failed = (results || []).filter((result) => !result.updated && !result.skipped).length;
  return `${moved} moved, ${skipped} skipped, ${failed} failed${notMoved ? `, ${agentCountLabel(notMoved)} not moved` : ""}`;
}

export function toolboxMoveTargetState(images, sourceReference, preferredTarget = "") {
  const options = (images || []).filter((image) => `${image.repository}:${image.tag}` !== sourceReference);
  const preferred = options.find((image) => image.name === preferredTarget);
  const defaultImage = options.find((image) => image.isDefault);
  return { options, target: preferred?.name || defaultImage?.name || "" };
}

export function agentCountLabel(count) {
  return `${count} agent${count === 1 ? "" : "s"}`;
}

export function toolboxMovePrompt(count, image, followers = 0) {
  const move = count === 1 ? `1 pinned agent still uses ${image}. Move it?` : `${count} pinned agents still use ${image}. Move them?`;
  return followers ? `${move} ${agentCountLabel(followers)} following this image will show Update available.` : move;
}

export function defaultImageChangePrompt(count) {
  return toolboxMovePrompt(count, "the previous default image");
}

export function toolboxMoveResultText(result, agent) {
  if (result.skipped) return `Skipped (${result.reason})`;
  if (result.updated && result.error) return `Moved, but the restart failed: ${result.error}`;
  if (!result.updated) return result.error || "Move failed";
  if (result.restarted) return "Moved and restarted";
  if (agent?.spec?.stopped) return "Moved; gets the image at its next start";
  return "Moved; restart pending";
}

export function toolboxAgentSkipReason(agent) {
  if (agent?.spec?.mode === "task") return "Task mode";
  if (agent?.spec?.provisioning) return "Provisioning";
  if (agent?.spec?.deleting) return "Deleting";
  if (agent?.spec?.restored === "not-deployed" || agent?.phase === "NotDeployed") return "Restored but not deployed";
  return "";
}

export function toolboxAgentSelectable(agent) {
  return !toolboxAgentSkipReason(agent);
}

// One entry per image change among the selected agents, with the names of the
// agents it applies to, so a large fleet doesn't get one warning per agent.
export function selectedAgentImageWarnings(agents, selectedIDs) {
  const selected = selectedIDs instanceof Set ? selectedIDs : new Set(selectedIDs || []);
  const groups = new Map();
  for (const agent of agents || []) {
    const change = agent.agentImageChange;
    if (!selected.has(agent.spec.id) || !change?.warning) continue;
    const key = `${change.warning.code}:${change.warning.fromVersion}>${change.warning.toVersion}`;
    if (!groups.has(key)) groups.set(key, { key, change, names: [] });
    groups.get(key).names.push(agent.spec.name);
  }
  return [...groups.values()];
}
