export const HANDOFF_STATE_TEXT = {
  pending: "Handoff pending while the task is queued or running.",
  submitted: "Handoff submitted.",
  missing: "No handoff: the agent finished without writing one",
  invalid: "Handoff is invalid.",
  disabled: "Handoff disabled for this task.",
};

export function handoffStateText(handoff) {
  if (handoff?.state === "submitted") return "";
  if (handoff?.state === "invalid" && handoff.reason) {
    let reason = handoff.reason.replace(/\b(\d+) bytes?\b/gi, (_, count) => {
      const kib = Number(count) / 1024;
      return Number.isInteger(kib) ? `${kib} KiB` : `${count} bytes`;
    });
    reason = reason.charAt(0).toUpperCase() + reason.slice(1);
    return `Invalid handoff: ${reason}`;
  }
  return HANDOFF_STATE_TEXT[handoff?.state] || "Handoff status unavailable.";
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
  const color = outcome === "completed" ? "border-emerald-500/40 text-emerald-700 dark:text-emerald-300" :
    outcome === "partial" || outcome === "blocked" || state === "missing" ? "border-amber-500/40 text-amber-700 dark:text-amber-300" :
    outcome === "failed" || state === "invalid" ? "border-red-500/40 text-red-700 dark:text-red-300" :
    "border-border text-muted-foreground";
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
