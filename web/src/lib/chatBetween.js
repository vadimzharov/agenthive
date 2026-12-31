// Conversations between two agents of a team (#1336 part E).
// Pure functions, no React. The types are in internal/chatapi/conversations.go.

// Title for a between-agent conversation thread in the list.
// "codex-2 and claude-1" or just the agent name when it's a regular conversation.
export function threadTitle(thread) {
  if (!thread.between) return thread.agentName;
  const { from, to } = thread.between;
  return `${from.agentName} and ${to.agentName}`;
}

// Team label for a between-agent conversation in the list.
export function threadTeam(thread) {
  return thread.between?.teamName ?? "";
}

// Whether this is a conversation between two agents (not with the owner).
export function isBetweenAgents(conversation) {
  return !!conversation?.between;
}

// The name of the agent that is currently working (the one with a run).
// Falls back to `to` when there's no run.
export function workingAgent(conversation) {
  if (!conversation?.between) return null;
  const agentId = conversation.run?.agentId ?? conversation.agentId;
  return [conversation.between.from, conversation.between.to].find((peer) => peer?.agentId === agentId) ?? conversation.between.to;
}

// Whether the owner can write in this conversation.
// An agent-to-agent conversation may still pause for an answer from its owner.
export function ownerCanWrite(conversation) {
  return !!conversation?.between && conversation.state === "asking";
}

// Return the displayed author and owner styling for a Chat entry. Without a
// between-agent payload this preserves regular conversation behavior.
export function chatEntryAuthor(item, me, between) {
  if (between) {
    const peer = [between.from, between.to].find((candidate) => candidate?.agentId === item.agentId);
    return { name: peer?.agentName ?? between.to.agentName, me: false, role: peer?.role ?? "" };
  }
  const name = !item.by || item.by === me ? "You" : ownerLabel(item.by);
  return { name, me: name === "You", role: "" };
}

export function otherPeer(between, agentId) {
  if (!between) return null;
  return [between.from, between.to].find((peer) => peer?.agentId !== agentId) ?? null;
}

// The delivery status text for an answer in a between-agent conversation.
export function betweenDeliveryText(item) {
  const { delivery, detail } = item.question || {};
  if (!delivery || delivery === "none") return "";
  switch (delivery) {
    case "pending": return detail ? `Not delivered yet: ${detail}` : "Not delivered yet";
    case "delivered": return detail ? `Delivered to the ${detail}` : "Delivered";
    case "failed": return detail ? `Couldn't be delivered: ${detail}` : "Couldn't be delivered";
    default: return "";
  }
}

// Whether the delivery text should be shown in green (delivered).
export function deliveryTone(item) {
  const delivery = item.question?.delivery;
  if (delivery === "delivered") return "success";
  if (delivery === "failed") return "danger";
  if (delivery === "pending") return "accent";
  return "";
}

// Message counter text: "6 of 20 messages without you"
export function messagesWithoutYouText(between) {
  if (!between) return "";
  if (between.paused) return "paused";
  return `${between.messages} of ${between.limit} messages without you`;
}

// Whether a thread with between is considered paused (waiting section).
// Already handled by thread.state === "paused" in isInWaiting.

// The reason text for a closed between-agent conversation.
export function closedReason(between) {
  return between?.closedReason ?? "";
}

// Title for the between-agent conversation detail header.
// "codex-2 and claude-1"
export function betweenHeaderTitle(between) {
  if (!between) return "";
  return `${between.from.agentName} and ${between.to.agentName}`;
}

// Subtitle for the between-agent conversation detail header.
// "Team payments · 6 of 20 messages without you"
export function betweenHeaderSubtitle(between) {
  if (!between) return "";
  const parts = [between.teamName];
  if (between.paused) parts.push("paused");
  else parts.push(`${between.messages} of ${between.limit} messages without you`);
  return parts.join(" \u00b7 ");
}

// Whether the conversation is closed.
export function isClosed(conversation) {
  return conversation?.between?.closedAt != null;
}

// The "from" conversation link text for a message in a between-agent conversation.
// When a message was asked from a separate conversation with the owner.
export function fromConversationText(between) {
  if (!between?.fromConversationId) return "";
  return "From a conversation with the owner";
}

// Whether a message was asked from an open terminal (no fromConversationId).
export function fromTerminal(between) {
  return !between?.fromConversationId;
}
import { ownerLabel } from "./owner.js";
