// "Used by" on the Harness Toolbox images table (#327, screen 17).

// Whether an instance runs the Toolbox. The API leaves out an empty
// capabilities map, so an agent without one has no Toolbox.
export function toolboxOn(instance) {
  return instance?.spec?.capabilities?.toolbox != null;
}

// The number of agents using a toolbox image row: agents with the Toolbox on
// whose image is the row's repository:tag, plus, for the default row, the
// agents that set no image of their own.
export function countAgentsWithToolboxImage(image, instances) {
  return agentsWithToolboxImage(image, instances).length;
}

export function agentsWithToolboxImage(image, instances) {
  const ref = `${image.repository}:${image.tag}`;
  return (instances || []).filter((inst) => {
    if (!toolboxOn(inst)) return false;
    const spec = inst?.spec || {};
    if (image.id && spec.followedToolboxImageId === image.id) return true;
    const own = spec.toolsImageRepository && spec.toolsImageTag ? `${spec.toolsImageRepository}:${spec.toolsImageTag}` : "";
    return own ? own === ref : !!image.isDefault;
  });
}

export function pinnedAgentsWithToolboxImage(image, instances) {
  return agentsWithToolboxImage(image, instances).filter((inst) => !inst?.spec?.followedToolboxImageId);
}

export function followersOfToolboxImage(image, instances) {
  return (instances || []).filter((inst) => toolboxOn(inst) && inst?.spec?.followedToolboxImageId === image.id);
}

export function missingToolboxImages(images, instances) {
  const catalogRefs = new Set((images || []).map((image) => `${image.repository}:${image.tag}`));
  const catalogIDs = new Set((images || []).map((image) => image.id).filter(Boolean));
  const groups = new Map();
  for (const inst of instances || []) {
    if (!toolboxOn(inst)) continue;
    const spec = inst?.spec || {};
    if (catalogIDs.has(spec.followedToolboxImageId)) continue;
    if (!spec.toolsImageRepository || !spec.toolsImageTag) continue;
    const ref = `${spec.toolsImageRepository}:${spec.toolsImageTag}`;
    if (catalogRefs.has(ref)) continue;
    groups.set(ref, [...(groups.get(ref) || []), inst]);
  }
  return [...groups].map(([reference, agents]) => ({ reference, agents }));
}
