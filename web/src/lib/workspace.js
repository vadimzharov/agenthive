export function workspaceViewState(status) {
  if (!status) return "closed";
  return ["closed", "starting", "open", "closing"].includes(status.status) ? status.status : "closed";
}
