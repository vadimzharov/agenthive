export function toolboxMoveSummary(results) {
  const moved = (results || []).filter((result) => result.updated).length;
  const skipped = (results || []).filter((result) => result.skipped).length;
  const failed = (results || []).filter((result) => !result.updated && !result.skipped).length;
  return `${moved} moved, ${skipped} skipped, ${failed} failed`;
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
