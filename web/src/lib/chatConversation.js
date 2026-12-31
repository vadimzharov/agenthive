// One open entry on the Chat page: its messages, the typed text, and what the
// text field does. Pure functions, no React. The types are in
// internal/chatapi/conversations.go.

import { effectiveOwner } from "./owner.js";

export const PAGE_SIZE = 100;

// The text under a message of the user.
export function messageStateText(item) {
  switch (item.state) {
    case "waiting":
      if (item.detail) return `Waiting. ${item.detail}`;
      if (item.ahead > 0) return `Waiting. The agent gets to ${item.ahead} other ${item.ahead === 1 ? "message" : "messages"} first.`;
      return "Waiting for the agent";
    case "rejected": return item.detail ? `Not delivered: ${item.detail}` : "Not delivered";
    case "cancelled": return "Cancelled";
    default: return ""; // what the agent does shows below the message
  }
}

// --- Conversation state ---
//
// items  entries in the order they were written, the oldest first
// more   whether there are older ones to load
// key    the entry the state is for, so that it isn't shown or loaded for the
//        next one before that is opened
// gen    grows when another conversation is opened: answers to requests made
//        before that are for the other one
// rev    grows with every change made here: a refresh requested before it
//        would bring back the old state

export function createConversationState() {
  return { key: "", gen: 0, rev: 0, conversation: null, items: [], more: false, loaded: false, error: "" };
}

const byId = (a, b) => a.id - b.id;

// The page is the truth for the range it covers, so that states change and
// deleted entries go. Older entries that were loaded before stay.
function mergeNewestPage(state, page, more) {
  if (!more || !page.length) return { items: page, more };
  const first = page[0].id;
  const older = state.items.filter((i) => i.id < first);
  // More new entries than fit on a page: start over, there may be a gap.
  if (!older.length || !state.items.some((i) => i.id >= first)) return { items: page, more };
  return { items: [...older, ...page], more: state.more };
}

export function conversationReducer(state, action) {
  if (action.gen !== undefined && action.gen !== state.gen) return state;
  if (action.rev !== undefined && action.rev !== state.rev) return state;

  switch (action.type) {
    case "open": // another conversation: nothing is loaded yet
      return { ...createConversationState(), key: action.key || "", gen: state.gen + 1, rev: state.rev + 1 };
    case "page": { // GET /api/chat/conversations/{id}
      const { items, more, ...conversation } = action.detail;
      return { ...state, ...mergeNewestPage(state, items || [], !!more), conversation, loaded: true, error: "" };
    }
    case "older": { // the page before the item `action.before`
      if (action.before !== oldestItemId(state)) return state;
      return { ...state, items: [...(action.detail.items || []), ...state.items], more: !!action.detail.more, error: "" };
    }
    case "failed": // loading failed: keep what's there
      return { ...state, loaded: true, error: action.error };
    case "item": // the server's answer to something the user did
      return {
        ...state, rev: state.rev + 1,
        items: [...state.items.filter((i) => i.id !== action.item.id), action.item].sort(byId),
      };
    default:
      return state;
  }
}

// The number to pass as `before` to get older entries.
export function oldestItemId(state) {
  return state.items.length ? state.items[0].id : 0;
}

// --- Typed text ---
//
// { [key]: text } for the whole page, so that it survives a refresh and
// opening another entry. An answer belongs to its question, not to the
// conversation: it must never be sent as something else.

export const answerDraft = (questionId) => `answer-${questionId}`;
export const messageDraft = (conversationId) => `message-${conversationId}`;

export function setDraft(drafts, key, text) {
  const next = { ...drafts };
  if (text) next[key] = text;
  else delete next[key];
  return next;
}

// Text typed for questions that somebody answered or dismissed meanwhile.
export function unsentAnswers(items, drafts) {
  return items
    .filter((i) => i.kind === "question" && i.question && i.question.status !== "open")
    .map((i) => ({ question: i.question, text: drafts[answerDraft(i.question.id)] || "" }))
    .filter((u) => u.text.trim());
}

// --- What the text field does ---
//
// mode         "answer", "message", "disabled" or "none"
// draftKey     where the typed text is kept, for "answer" and "message"
// question     the question to answer, for "answer"
// placeholder  also the reason, for "disabled"
// hint         the text below the field
// title        for "none": why there's no field

const none = (title) => ({ mode: "none", title });
const disabled = (placeholder) => ({ mode: "disabled", placeholder, hint: "" });

// For a question or note from a terminal or a task.
export function questionComposer(question) {
  if (question.kind === "note") return none("You can't reply to a note");
  const task = !!question.origin?.taskId;
  if (question.status !== "open") return none(task ? "This question came from a task" : "This session continues in the terminal");
  return {
    mode: "answer", question, draftKey: answerDraft(question.id),
    placeholder: task ? "Your answer. The task continues with it." : "Your answer. The agent continues in its terminal session.",
    hint: task ? "The answer goes to the task that asked" : "The answer goes to the session that asked",
  };
}

// For a conversation. `agent` is what the page knows about the agent:
// { exists, hasChat, stopped }.
export function conversationComposer({ conversation, items }, agent) {
  if (!conversation) return none("");
  if (!agent.exists) return disabled("This agent was deleted.");

  // Between-agent conversations: no text field, except to answer a question
  // to the owner (state "asking" with an open question).
  if (conversation.between) {
    // Find the question this owner should answer: an agent needs owner input.
    if (conversation.state === "asking") {
      // Find the open question to the owner in the items.
      const open = items.find((i) => i.kind === "question" && !i.question?.to && i.question?.status === "open");
      if (open) {
        return {
          mode: "answer", question: open.question, draftKey: answerDraft(open.question.id),
          placeholder: "Your answer. The agent continues with it.", hint: "Runs without asking for permissions, like a task",
        };
      }
    }
    if (conversation.between.closedAt) return none("This conversation is closed");
    return none("You can read this conversation, but not write in it");
  }

  // An answer comes before a new message, and the oldest question first.
  const open = items.find((i) => i.kind === "question" && !i.question?.to && i.question?.status === "open");
  if (open) {
    return {
      mode: "answer", question: open.question, draftKey: answerDraft(open.question.id),
      placeholder: "Your answer. The agent continues with it.", hint: "Runs without asking for permissions, like a task",
    };
  }
  if (conversation.state === "asking") return disabled("Load the older entries to answer the open question.");
  if (!agent.hasChat) return disabled("Add Chat to the agent to write to it.");
  if (agent.stopped) return disabled("Start the agent to write to it.");
  return {
    mode: "message", draftKey: messageDraft(conversation.id),
    placeholder: {
      working: "You can write now. The agent gets it after this run.",
      "asking-agent": "You can write now. The agent gets it after this work.",
      waiting: "Add something. It is sent after the message above.",
    }[conversation.state] || `Write to ${conversation.agentName}`,
    hint: "Runs without asking for permissions, like a task",
  };
}

// --- What the page shows ---

// The agents the user can write to or has entries of, by name. Only owners
// use Chat with an agent, admins included.
export function chatAgents(instances, threads, user, authMode) {
  const agents = new Map();
  for (const { spec, activeTask } of instances || []) {
    if (!spec || spec.mode === "task") continue;
    if (authMode !== "none" && effectiveOwner(spec.owner) !== effectiveOwner(user?.subject)) continue;
    agents.set(spec.id, {
      id: spec.id, name: spec.name, exists: true, stopped: !!spec.stopped,
      hasChat: spec.capabilities?.chat != null, busy: activeTask?.status === "Running" || activeTask?.queuedCount > 0,
    });
  }
  for (const t of threads) {
    if (!agents.has(t.agentId)) agents.set(t.agentId, { id: t.agentId, name: t.agentName, exists: false, stopped: false, hasChat: false, busy: false });
  }
  return [...agents.values()].sort((a, b) => a.name.localeCompare(b.name));
}

// Entries with where the active run goes: below what it's about, above the
// messages that still wait.
export function withActiveRun(items, run, asking = false) {
  if (!run) return items;
  const firstWaiting = items.findIndex((i) => i.kind === "message" && i.state === "waiting");
  const at = firstWaiting < 0 ? items.length : firstWaiting;
  return [...items.slice(0, at), { id: "run", kind: "working", run, asking }, ...items.slice(at)];
}

// A run can write several entries. Its duration and output belong to the last.
export function lastEntryOfRun(items) {
  const last = new Map();
  for (const i of items) if (i.kind !== "message" && i.run?.endedAt) last.set(i.run.id, i.id);
  return new Set(last.values());
}

// "48s", "6m 40s", "1h 5m"
export function duration(from, to) {
  const s = Math.max(0, Math.round((new Date(to) - new Date(from)) / 1000));
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`;
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`;
}

// "10:22" today, with the date before that.
export function entryTime(at, now = new Date()) {
  const date = new Date(at);
  const time = date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  return date.toDateString() === now.toDateString() ? time : `${date.toLocaleDateString()} ${time}`;
}

export const initials = (name) => (name ? name[0].toUpperCase() + name.slice(1, 2) : "?");
