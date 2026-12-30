// Chat conversation state: one open conversation (items, refresh, drafts, composer).
// Pure functions, no React.

// --- Item kind labels ---

export function itemKindLabel(kind) {
  switch (kind) {
    case "message": return "Message";
    case "reply": return "Reply";
    case "question": return "Question";
    case "note": return "Note";
    case "failure": return "Failure";
    default: return kind || "";
  }
}

// --- Message state labels ---

export function messageStateLabel(state, detail) {
  switch (state) {
    case "waiting": return detail ? `Waiting for the agent: ${detail}` : "Waiting for the agent";
    case "running": return "Working";
    case "done": return "Delivered to the agent";
    case "rejected": return detail ? `Not delivered: ${detail}` : "Not delivered";
    case "cancelled": return "Cancelled";
    default: return state || "";
  }
}

export function messageStateColor(state) {
  switch (state) {
    case "waiting": return "";
    case "running": return "sky";
    case "done": return "ok";
    case "rejected": return "red";
    case "cancelled": return "";
    default: return "";
  }
}

// --- Conversation state ---
//
// conversation the ConversationDetail from the server
// items      Item[] newest entries, oldest first (from ConversationDetail.Items)
// older      Item[] older entries loaded via "before" cursor
// more       whether there are older entries to load
// loaded     whether the first page has been fetched
// error      last error message, "" on success
// drafts     Map<itemId, text> typed answers, keyed by item ID
// selectedId the currently focused item ID
// gen        grows when the conversation changes: stale requests are ignored
// rev        grows with local changes (send, cancel): a refresh before it
//            would bring back the old state

export const PAGE_SIZE = 100;

export function createConversationState() {
  return {
    conversation: null,
    items: [],
    older: [],
    more: false,
    loaded: false,
    error: "",
    drafts: {},
    selectedId: null,
    gen: 0,
    rev: 0,
  };
}

// Merge the newest page into the items list.
function mergeItems(state, items, more) {
  const knownIds = new Set(state.items.map((i) => i.id));
  const added = items.filter((i) => !knownIds.has(i.id));
  return {
    items: [...state.items, ...added],
    more,
  };
}

// Determine what the composer should do for the given conversation state.
// Returns { action, reason } where action is one of:
//   "answer"    - answer an open question (oldest first)
//   "send"      - send a new message
//   "disabled"  - composer is disabled with a reason
//   "absent"    - no composer (answered terminal question, note)
export function composerAction(state) {
  if (!state.conversation) return { action: "absent", reason: "" };

  const conv = state.conversation;

  // Check for open questions in the conversation's items.
  const openQuestions = state.items
    .filter((item) => item.kind === "question" && item.question && item.question.status === "open")
    .sort((a, b) => a.at - b.at); // oldest first

  if (openQuestions.length > 0) {
    return { action: "answer", reason: "Your answer. The agent continues with it." };
  }

  // Check conversation state.
  switch (conv.state) {
    case "working":
      return { action: "send", reason: "You can write now. The agent gets it after this run." };
    case "asking":
      return { action: "send", reason: "Runs without asking for permissions, like a task" };
    case "waiting":
      return { action: "send", reason: "Add something. It is sent after the message above." };
    case "rejected":
      return { action: "disabled", reason: "Start the agent to write to it." };
    case "failed":
      return { action: "send", reason: "Write to " + conv.agentName };
    case "done":
      return { action: "send", reason: "Runs without asking for permissions, like a task" };
    default:
      return { action: "send", reason: "Runs without asking for permissions, like a task" };
  }
}

// Find the oldest open question that should be answered.
export function questionToAnswer(state) {
  const open = state.items
    .filter((i) => i.kind === "question" && i.question && i.question.status === "open");
  if (open.length === 0) return null;
  // Answer oldest first (by `at` time, then by ID).
  open.sort((a, b) => a.at - b.at || a.id - b.id);
  return open[0];
}

export function conversationReducer(state, action) {
  if (action.gen !== undefined && action.gen !== state.gen) return state;
  if (action.rev !== undefined && action.rev !== state.rev) return state;

  switch (action.type) {
    case "open": // open a new conversation
      return {
        ...createConversationState(),
        conversation: action.conversation,
        items: action.items || [],
        more: action.more || false,
        loaded: true,
        gen: state.gen + 1,
        rev: state.rev + 1,
      };

    case "page": // refresh the conversation
      return {
        ...state,
        ...mergeItems(state, action.items, action.more),
        conversation: action.conversation || state.conversation,
        loaded: true,
        error: "",
      };

    case "older": // load older items
      return {
        ...state,
        older: [...action.items, ...state.older],
        more: action.more,
        error: "",
      };

    case "failed":
      return { ...state, loaded: true, error: action.error };

    case "draft":
      return {
        ...state,
        drafts: action.text
          ? { ...state.drafts, [action.id]: action.text }
          : (() => { const d = { ...state.drafts }; delete d[action.id]; return d; })(),
      };

    case "item": // update a single item
      return {
        ...state,
        items: state.items.map((i) => i.id === action.item.id ? action.item : i),
      };

    case "sent": // a message was sent
      return {
        ...state,
        rev: state.rev + 1,
        items: [...state.items, action.item],
        drafts: (() => { const d = { ...state.drafts }; delete d[action.itemId]; return d; })(),
      };

    case "select":
      return { ...state, selectedId: action.id };

    case "deselect":
      return { ...state, selectedId: null };

    default:
      return state;
  }
}

// All items in display order (oldest first): older items, then current items.
export function allItems(state) {
  return [...state.older, ...state.items];
}

// Find an item by ID in either list.
export function findItem(state, id) {
  return state.items.find((i) => i.id === id)
    || state.older.find((i) => i.id === id)
    || null;
}

// The oldest item ID for "load more" cursor.
export function oldestItemId(state) {
  return state.items.length > 0 ? state.items[0].id : 0;
}
