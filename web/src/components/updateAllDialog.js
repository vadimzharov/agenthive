export function updateAllDialogView(results) {
  if (!results) {
    return { mode: "confirm", title: "Update all outdated agents?" };
  }

  return {
    mode: "results",
    title: results.errors > 0 ? "Update finished with errors" : "Agents updated",
    summary: `${results.updated || 0} updated · ${results.skipped || 0} skipped · ${results.errors || 0} failed`,
  };
}
