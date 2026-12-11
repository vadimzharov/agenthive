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

export function handoffBadge(handoff) {
  const state = handoff?.state;
  const outcome = state === "submitted" ? handoff?.outcome : "";
  const label = outcome && outcome !== "unspecified" ? outcome : ({
    submitted: "submitted",
    missing: "no handoff",
    invalid: "invalid",
    pending: "pending",
    disabled: "disabled",
  })[state] || "unavailable";
  const color = outcome === "completed" ? "text-emerald-700 dark:text-emerald-300" :
    outcome === "partial" || outcome === "blocked" ? "text-amber-700 dark:text-amber-300" :
    outcome === "failed" || state === "invalid" ? "text-red-700 dark:text-red-300" :
    "text-muted-foreground";
  return { label, color };
}

export function isSafeArtifactURL(value) {
  try {
    const protocol = new URL(String(value)).protocol;
    return protocol === "http:" || protocol === "https:";
  } catch {
    return false;
  }
}
