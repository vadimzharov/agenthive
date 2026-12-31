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
  if (item.agentId || item.kind !== "message") return { name: agentName, me: false, role: "" };
  const name = !item.by || item.by === me ? "You" : ownerLabel(item.by);
  return { name, me: name === "You", role: "" };
}

export function otherPeer(between, agentId) {
  if (!between) return null;
  return [between.from, between.to].find((peer) => peer?.agentId !== agentId) ?? null;
}

// The message that a reply answered. An agent that asks back answers in a
// later run, so the text decides, and the run only if the text was cut. A
// question that had already failed (stopped, left the team) doesn't count:
// the agent that asked got the reason, not this reply.
export function deliveryItemForReply(items, reply) {
  const asked = items.filter((item) => item.kind === "message" && item.question?.to?.agentId === reply.agentId && !item.question.answer?.failed);
  return asked.findLast((item) => item.question.answer?.text === reply.text)
    || asked.find((item) => item.run?.id && item.run.id === reply.run?.id)
    || null;
}

// What became of an answer. `asker` is the name of the agent that asked.
export function betweenDeliveryText(item, asker = "the agent") {
  const { delivery, detail, origin } = item?.question || {};
  const place = origin?.sessionId ? `the terminal of ${asker}` : asker;
  switch (delivery) {
    case "pending": return detail ? `Not delivered yet: ${detail}` : "Not delivered yet";
    case "delivered": return `Delivered to ${place}`;
    case "failed": return detail ? `Couldn't be delivered: ${detail}` : "Couldn't be delivered";
    default: return "";
  }
}

// Whether the delivery text should be shown in green (delivered).
export function deliveryTone(item) {
  const delivery = item?.question?.delivery;
  if (delivery === "delivered") return "success";
  if (delivery === "failed") return "danger";
  if (delivery === "pending") return "accent";
  return "";
}

// Message counter text: "6 of 20 messages without you"
// The question that waits behind the limit is counted, but it isn't sent yet.
const messagesSent = (between) => Math.min(between.messages, between.limit);

export function messagesWithoutYouText(between) {
  if (!between) return "";
  return `${messagesSent(between)} of ${between.limit} messages without you`;
}

// Title for the between-agent conversation detail header.
// "codex-2 and claude-1"
export function betweenHeaderTitle(between) {
  if (!between) return "";
  return `${between.from.agentName} and ${between.to.agentName}`;
}

// Subtitle for the between-agent conversation detail header.
// "Team payments · 6 of 20 messages without you", "· paused" or "· closed"
export function betweenHeaderSubtitle(between) {
  if (!between) return "";
  const state = between.closedAt ? "closed" : between.paused ? "paused" : messagesWithoutYouText(between);
  return `Team ${between.teamName} \u00b7 ${state}`;
}

// Whether the conversation is closed.
export function isClosed(conversation) {
  return conversation?.between?.closedAt != null;
}

export function betweenControls(conversation) {
  if (!conversation?.between || isClosed(conversation)) return [];
  return conversation.between.paused ? ["continue", "stop"] : ["pause", "stop"];
}

// Why a conversation is closed. The stored reason is written for the agents.
export function closedText(between) {
  return `Closed. ${(between.closedReason || "").replace(/^Your owner stopped/, "You stopped")}`.trim();
}

// The bar of a paused conversation, null for all others.
export function pausedBar(between) {
  if (!between?.paused || between.closedAt) return null;
  const both = betweenHeaderTitle(between);
  const stop = "If you stop, the agent that waits is told and gets no answer.";
  return between.pausedByOwner
    ? { title: `You paused ${both}`, text: `New messages wait in all their conversations until you continue. ${stop}` }
    : { title: `Paused: ${both} sent ${messagesSent(between)} messages without you`, text: `All their conversations count together. Continue allows ${between.limit} more. ${stop}` };
}
