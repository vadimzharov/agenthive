import { clsx } from "clsx";
import { twMerge } from "tailwind-merge";

export function cn(...inputs) {
  return twMerge(clsx(inputs));
}

// Describe the update-available state for display in tooltips, dialogs,
// and warnings. Handles three cases:
//   - renderedBy === "unknown" → "rendered by an older AgentHive (now <current>)"
//   - renderedBy !== current → "rendered by <renderedBy> (now <current>)"
//   - equal → no version mention (the reasons explain what changed)
export function describeUpdate(ua) {
  if (!ua) return "";
  const parts = [];
  if (ua.renderedBy === "unknown") {
    parts.push(`rendered by an older AgentHive (now ${ua.current})`);
  } else if (ua.renderedBy !== ua.current) {
    parts.push(`rendered by ${ua.renderedBy} (now ${ua.current})`);
  }
  return parts.join("; ");
}

export function formatRelativeTime(date) {
  const diff = Date.now() - new Date(date).getTime();
  const mins = Math.floor(diff / 60000);
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins}m ago`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs}h ago`;
  const days = Math.floor(hrs / 24);
  return `${days}d ago`;
}
