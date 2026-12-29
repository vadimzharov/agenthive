// Chat question logic: state labels, sorting, merging refreshes,
// sidebar count. Pure functions, no React.

// --- State & sorting helpers ---

// Human-readable label for a question's status.
export function statusLabel(status) {
  switch (status) {
    case "open": return "Open";
    case "answered": return "Answered";
    case "closed": return "Closed";
    case "note": return "Note";
    default: return status || "Unknown";
  }
}

// Human-readable label for a question's kind.
export function kindLabel(kind) {
  switch (kind) {
    case "question": return "Question";
    case "note": return "Note";
    default: return kind || "Unknown";
  }
}

// Human-readable label for delivery state.
export function deliveryLabel(delivery, detail) {
  switch (delivery) {
    case "none": return "";
    case "pending": return detail ? `Waiting for the agent: ${detail}` : "Waiting for the agent";
    case "delivered": return "Delivered to the agent";
    case "failed": return detail ? `Couldn't be delivered: ${detail}` : "Couldn't be delivered";
    default: return delivery || "";
  }
}

// Returns the display status for a question (open, answered, closed, note).
export function questionState(q) {
  return q.status || "open";
}

// Sort questions by ID (ascending = oldest first).
export function sortOldestFirst(a, b) {
  return a.id - b.id;
}

// Sort questions by ID (descending = newest first).
export function sortNewestFirst(a, b) {
  return b.id - a.id;
}

// Merge a refreshed list into the existing one, preserving the order.
// New questions are appended; updated questions replace their existing copy.
export function mergeRefresh(existing, fresh) {
  const map = new Map(existing.map((q) => [q.id, q]));
  for (const q of fresh) {
    map.set(q.id, q);
  }
  return Array.from(map.values());
}

// Count open questions from a list.
export function countOpen(questions) {
  return questions.filter((q) => q.status === "open").length;
}

// Format the channel name for display.
export function channelLabel(channel) {
  switch (channel) {
    case "web": return "Web";
    case "telegram": return "Telegram";
    default: return channel || "Unknown";
  }
}
