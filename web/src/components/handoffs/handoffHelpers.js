export const HANDOFF_STATE_TEXT = {
  pending: "Handoff pending while the task is queued or running.",
  submitted: "Handoff submitted.",
  missing: "No handoff: the agent finished without writing one",
  invalid: "Handoff is invalid.",
  disabled: "Handoff disabled for this task.",
};

export function handoffStateText(handoff) {
  const text = HANDOFF_STATE_TEXT[handoff?.state] || "Handoff status unavailable.";
  return handoff?.state === "invalid" && handoff.reason ? `${text} ${handoff.reason}` : text;
}

export function isSafeArtifactURL(value) {
  try {
    const protocol = new URL(String(value)).protocol;
    return protocol === "http:" || protocol === "https:";
  } catch {
    return false;
  }
}
