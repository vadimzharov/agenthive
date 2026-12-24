export function toolboxMoveSummary(results) {
  const moved = (results || []).filter((result) => result.updated).length;
  const skipped = (results || []).filter((result) => result.skipped).length;
  const failed = (results || []).filter((result) => !result.updated && !result.skipped).length;
  return `${moved} moved, ${skipped} skipped, ${failed} failed`;
}
