// One open entry on the Chat page: its messages, the typed text, and what the
// text field does. Pure functions, no React. The types are in
// internal/chatapi/conversations.go.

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
// gen    grows when another conversation is opened: answers to requests made
//        before that are for the other one
// rev    grows with every change made here: a refresh requested before it
//        would bring back the old state

export function createConversationState() {
  return { gen: 0, rev: 0, conversation: null, items: [], more: false, loaded: false, error: "" };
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
      return { ...createConversationState(), gen: state.gen + 1, rev: state.rev + 1 };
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

  // An answer comes before a new message, and the oldest question first.
  const open = items.find((i) => i.kind === "question" && i.question?.status === "open");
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
      waiting: "Add something. It is sent after the message above.",
    }[conversation.state] || `Write to ${conversation.agentName}`,
    hint: "Runs without asking for permissions, like a task",
  };
}
