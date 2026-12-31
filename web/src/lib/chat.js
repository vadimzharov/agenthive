// Chat page logic: labels and the state of the question list.
// Pure functions, no React.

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

// Format the channel name for display.
export function channelLabel(channel) {
  switch (channel) {
    case "web": return "Web";
    case "telegram": return "Telegram";
    default: return channel || "Unknown";
  }
}

// The setting for how long history is kept, as typed.
export function validHistoryDays(text) {
  return /^\d{1,4}$/.test(text) && Number(text) >= 1 && Number(text) <= 3650;
}

const wholeNumber = (max) => (text) => (/^\d{1,6}$/.test(text) && Number(text) >= 1 && Number(text) <= max ? "" : max < 1e5 ? `Enter a whole number from 1 to ${max}.` : "Enter a whole number, 1 or more.");

// The limits for conversations, in the order they're shown. Values are kept
// as typed; an empty limit for the install means none, 0 in the API.
export const chatLimits = {
  maxRunsPerUser: { label: "Runs at the same time, per user", help: "Each run works on one message or answer. More messages wait.", error: wholeNumber(999999) },
  maxRuns: { label: "Runs at the same time, whole install", help: "Empty: no limit.", error: (text) => (text === "" ? "" : wholeNumber(999999)(text)) },
  messagesPerHour: { label: "Messages per agent and hour", help: "Further messages are refused.", error: wholeNumber(999999) },
  runMinutes: { label: "Longest run", help: "Minutes, 1 to 1440. A longer run is stopped.", error: wholeNumber(1440) },
};

// Messages between two agents before a pause (#1336 part E).
export const validMessagesBetweenAgents = (text) => (/^\d{1,4}$/.test(text) && Number(text) >= 2 && Number(text) <= 1000);

export function chatLimitsForm(settings) {
  return Object.fromEntries(Object.keys(chatLimits).map((k) => [k, k === "maxRuns" && !settings[k] ? "" : String(settings[k])]));
}

export function chatLimitsPayload(form) {
  return Object.fromEntries(Object.keys(chatLimits).map((k) => [k, Number(form[k])]));
}

// What the page offers for Telegram: "account" (connect or show the user's
// account), "setup" and "ask-admin" when the install has no bot, or "" while
// that isn't known. Without the last two, the missing button looks like a bug.
export function telegramOffer({ channel, loaded, isAdmin }) {
  if (channel) return "account";
  if (!loaded) return "";
  return isAdmin ? "setup" : "ask-admin";
}

// Build a Map<agentId, count> from open questions, for the agents table.
export function openQuestionsByAgent(questions) {
  const counts = new Map();
  for (const q of questions || []) {
    if (q.status === "open" && !q.to) {
      counts.set(q.agentId, (counts.get(q.agentId) || 0) + 1);
    }
  }
  return counts;
}
