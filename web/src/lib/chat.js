// Chat question logic: state labels, sorting, merging refreshes,
// sidebar count, and the page state reducer.
// Pure functions, no React.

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

// --- Page state reducer ---
//
// The ChatPage state is managed by this reducer so that the merge logic
// (items 3-7 of the review) is testable without React.
//
// State shape:
//   {
//     questions: Question[],       // displayed questions
//     view: "open" | "all",        // current view
//     loaded: boolean,             // first fetch completed
//     loadingError: string | null, // error from initial load / refresh
//     serverMinId: number | null,  // smallest id loaded (for pagination)
//     serverMore: boolean,         // server said there are more pages
//     requestId: number,           // monotonic counter for stale-response filtering
//     newAnnouncement: string | null, // screen-reader announcement
//   }

function isQuestionOpen(q) {
  return q.status === "open";
}

function replaceOrAppend(existing, fresh) {
  // Replace questions that exist in both, append new ones at the end.
  const map = new Map(existing.map((q) => [q.id, q]));
  for (const q of fresh) {
    map.set(q.id, q);
  }
  return Array.from(map.values());
}

// Merge a fresh page of questions into the existing list.
// For the "open" view on refresh: the server's list is the truth — replace
// entirely. For "all" view on refresh: merge (keep older loaded ones,
// update/add new ones at the front). For "all" on load-more: append
// older questions below.
function mergeQuestions(state, fresh, { isRefresh, isLoadMore }) {
  const { questions, view } = state;

  if (isRefresh) {
    if (view === "open") {
      // Open view: server is the truth. But keep cards the user is
      // typing in — they are preserved by the component's answerDrafts.
      // Replace the questions list entirely (sorted oldest-first).
      const sorted = [...fresh].sort(sortOldestFirst);
      return sorted;
    }
    // All view: merge — keep older loaded questions, update/add new ones.
    // Server returns newest first; prepend the fresh batch and deduplicate.
    const map = new Map(fresh.map((q) => [q.id, q]));
    // Add existing questions not in the fresh batch (older ones).
    for (const q of questions) {
      if (!map.has(q.id)) map.set(q.id, q);
    }
    // Sort newest first for "all" view.
    return Array.from(map.values()).sort(sortNewestFirst);
  }

  if (isLoadMore) {
    // Load more: append older questions (they are newer-than-current-min).
    const map = new Map(questions.map((q) => [q.id, q]));
    for (const q of fresh) {
      if (!map.has(q.id)) map.set(q.id, q);
    }
    return Array.from(map.values()).sort(sortNewestFirst);
  }

  // Initial load: just the fresh data, sorted appropriately.
  const sorted = [...fresh].sort(view === "open" ? sortOldestFirst : sortNewestFirst);
  return sorted;
}

export function chatReducer(state, action) {
  switch (action.type) {
    case "INIT_LOAD": {
      // First fetch completed.
      const { questions, more } = action;
      const sorted = [...questions].sort(state.view === "open" ? sortOldestFirst : sortNewestFirst);
      const minId = questions.length > 0 ? Math.min(...questions.map((q) => q.id)) : null;
      return {
        ...state,
        questions: sorted,
        loaded: true,
        loadingError: null,
        serverMinId: minId,
        serverMore: !!more,
        requestId: state.requestId + 1,
      };
    }

    case "INIT_LOAD_ERROR": {
      return {
        ...state,
        loaded: true,
        loadingError: action.error || "Could not load questions.",
        serverMinId: null,
        serverMore: false,
        requestId: state.requestId + 1,
      };
    }

    case "REFRESH": {
      // Periodic refresh or manual refresh.
      const { questions, more } = action;
      const newQuestions = mergeQuestions(state, questions, { isRefresh: true, isLoadMore: false });
      // Detect new questions for announcement.
      const oldIds = new Set(state.questions.map((q) => q.id));
      const newOnes = questions.filter((q) => !oldIds.has(q.id) && isQuestionOpen(q));
      let announcement = null;
      if (newOnes.length > 0 && newOnes[0].agentName) {
        announcement = `New question from ${newOnes[0].agentName}`;
        if (newOnes.length > 1) announcement += ` and ${newOnes.length - 1} more`;
      }
      // Handle conflict resolution: if an open question now has an answer
      // from someone else, mark it for the component to show.
      const minId = questions.length > 0 ? Math.min(...questions.map((q) => q.id)) : state.serverMinId;
      return {
        ...state,
        questions: newQuestions,
        serverMinId: minId,
        serverMore: !!more,
        requestId: state.requestId + 1,
        newAnnouncement: announcement,
      };
    }

    case "LOAD_MORE": {
      const { questions, more } = action;
      const merged = mergeQuestions(state, questions, { isRefresh: false, isLoadMore: true });
      const minId = questions.length > 0
        ? Math.min(state.serverMinId ?? Infinity, ...questions.map((q) => q.id))
        : state.serverMinId;
      return {
        ...state,
        questions: merged,
        serverMinId: minId,
        serverMore: !!more,
        requestId: state.requestId + 1,
      };
    }

    case "LOAD_MORE_ERROR": {
      return {
        ...state,
        loadingError: action.error || "Could not load more questions.",
      };
    }

    case "ANSWERED_LOCALLY": {
      // The user just sent an answer. Optimistically update the question.
      const { questionId, answer } = action;
      const questions = state.questions.map((q) => {
        if (q.id === questionId) {
          return { ...q, status: "answered", answer };
        }
        return q;
      });
      return {
        ...state,
        questions,
        requestId: state.requestId + 1,
      };
    }

    case "ANSWER_CONFLICT": {
      // 409: someone else answered first. Show the winning answer.
      const { questionId, winningAnswer } = action;
      const questions = state.questions.map((q) => {
        if (q.id === questionId) {
          return {
            ...q,
            status: "answered",
            answer: winningAnswer,
            conflict: true,
          };
        }
        return q;
      });
      return {
        ...state,
        questions,
        requestId: state.requestId + 1,
      };
    }

    case "DISMISSED_LOCALLY": {
      // The user dismissed a question. Mark it as closed.
      const { questionId } = action;
      const questions = state.questions.map((q) => {
        if (q.id === questionId) {
          return { ...q, status: "closed" };
        }
        return q;
      });
      return {
        ...state,
        questions,
        requestId: state.requestId + 1,
      };
    }

    case "VIEW_CHANGED": {
      // Switch view or agent filter — reset the question list.
      const { view } = action;
      return {
        ...state,
        view,
        questions: [],
        loaded: false,
        loadingError: null,
        serverMinId: null,
        serverMore: false,
        requestId: state.requestId + 1,
      };
    }

    case "CLEAR_ANNOUNCEMENT": {
      return {
        ...state,
        newAnnouncement: null,
      };
    }

    default:
      return state;
  }
}

// Initial state for the chat page reducer.
export function createChatState(view = "open") {
  return {
    questions: [],
    view,
    loaded: false,
    loadingError: null,
    serverMinId: null,
    serverMore: false,
    requestId: 0,
    newAnnouncement: null,
  };
}
