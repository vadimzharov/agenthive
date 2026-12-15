// Determine whether an edit save should open the restart confirmation
// dialog. Used by both AgentPage and AgentsPage so the logic is
// consistent (issue #1017, item 4).
export function shouldShowRestartAfterSave(updated) {
  return !!(updated?.restartPending && updated.spec?.mode != null && updated.spec.mode !== "task");
}
