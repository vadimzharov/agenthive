// "Used by" on the Harness Toolbox images table (#327, screen 17).

// Whether an instance runs the Toolbox: presence in the capabilities map
// (#324), else the legacy flags (same rule as capabilityIdsOf).
export function toolboxOn(instance) {
  const spec = instance?.spec || {};
  if (spec.capabilities && typeof spec.capabilities === "object") return spec.capabilities.toolbox != null;
  return spec.toolboxDisabled !== true && instance?.toolboxEnabled !== false;
}

// The number of agents using a toolbox image row: agents with the Toolbox on
// whose image is the row's repository:tag, plus, for the default row, the
// agents that set no image of their own.
export function countAgentsWithToolboxImage(image, instances) {
  const ref = `${image.repository}:${image.tag}`;
  let count = 0;
  for (const inst of instances || []) {
    if (!toolboxOn(inst)) continue;
    const spec = inst?.spec || {};
    const own = spec.toolsImageRepository && spec.toolsImageTag ? `${spec.toolsImageRepository}:${spec.toolsImageTag}` : "";
    if (own ? own === ref : !!image.isDefault) count++;
  }
  return count;
}
