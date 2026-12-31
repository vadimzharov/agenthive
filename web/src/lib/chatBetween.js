import { ownerLabel } from "./owner.js";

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
export function chatEntryAuthor(item, me, between, agentName = "Agent") {
  if (between) {
    const peer = [between.from, between.to].find((candidate) => candidate?.agentId === item.agentId);
    return { name: peer?.agentName ?? between.to.agentName, me: false, role: peer?.role ?? "" };
  }
  if (item.kind === "reply") return { name: agentName, me: false, role: "" };
  if (item.agentId) return { name: agentName, me: false, role: "" };
  const name = !item.by || item.by === me ? "You" : ownerLabel(item.by);
  return { name, me: name === "You", role: "" };
}

export function otherPeer(between, agentId) {
  if (!between) return null;
  return [between.from, between.to].find((peer) => peer?.agentId !== agentId) ?? null;
}

export function deliveryItemForReply(items, reply) {
  if (!reply) return null;
  return items.find((item) => item.question?.delivery && item.question.delivery !== "none" && item.run?.id && item.run.id === reply.run?.id)
    || items.find((item) => item.question?.id && item.question.id === reply.question?.id)
    || null;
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
  const parts = [between.teamName, messagesWithoutYouText(between)];
  if (between.closedAt) parts.push("closed");
  else if (between.paused) parts.push("paused");
  return parts.join(" \u00b7 ");
}

// Whether the conversation is closed.
export function isClosed(conversation) {
  return conversation?.between?.closedAt != null;
}

export function betweenControls(conversation) {
  if (!conversation?.between || isClosed(conversation)) return [];
  return conversation.state === "paused" ? ["continue", "stop"] : ["pause", "stop"];
}

export function betweenStatusText(conversation) {
  if (!conversation?.between) return "";
  if (isClosed(conversation)) return `Closed${closedReason(conversation.between) ? `. ${closedReason(conversation.between)}` : ""}`;
  if (conversation.state !== "paused") return "";
  return conversation.between.pausedByOwner
    ? "You paused this conversation. Continue lets the agents talk again; Stop tells the waiting agent and ends the conversation without an answer."
    : "The agents paused after reaching the message limit across all their conversations. Continue lets them talk again; Stop tells the waiting agent and ends the conversation without an answer.";
}
