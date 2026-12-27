const STEP_NAMES = {
  agent: "agent",
  repos: "repositories",
  caps: "capabilities",
  skills: "skills",
  creds: "credentials",
  network: "network",
  parameters: "parameters",
  review: "review",
};

export function helperPlaceForDialog({ activeStepID, createView, templateMode, editingName }) {
  const step = STEP_NAMES[activeStepID] || "agent";
  if (createView === "template" && !templateMode) return "new-agent/from-template";
  const kind = templateMode ? "template" : editingName ? "edit-agent" : "new-agent";
  return `${kind}/${step}`;
}
