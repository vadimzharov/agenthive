// Chat list state: threads (conversations, questions, notes).
// Pure functions, no React.

// --- Thread state labels and colors ---

// Human-readable label for the thread state badge.
export function threadStateLabel(state) {
  switch (state) {
    case "asking": return "Waiting for you";
    case "working": return "Working";
    case "waiting": return "Waiting for the agent";
    case "rejected": return "Not delivered";
    case "failed": return "Failed";
    case "done": return "";
    default: return state || "";
  }
}

// CSS color class for the thread state tag.
export function threadStateColor(state) {
  switch (state) {
    case "asking": return "acc";
    case "working": return "sky";
    case "waiting": return "";
    case "rejected": return "red";
    case "failed": return "red";
    case "done": return "ok";
    default: return "";
  }
}

// --- List state ---
//
// threads    Thread[] from the server, newest first
// waiting    Thread[] in "asking" state, oldest first (first page only)
// more       whether there are more Recent threads to load
// next       cursor string for the next page, "" on the last page
// agent      agent ID filter, "" for all
// loaded     whether the first page has been fetched
// error      last error message, "" on success
// selectedId the currently selected thread ID (conversation or question)
//
// Paging cursor uses (updatedAt, id) to avoid skipping or repeating entries
// when new items appear between pages.

export const PAGE_SIZE = 50;

export function createThreadsState(agent = "") {
  return {
    threads: [],
    waiting: [],
    more: false,
    next: "",
    agent,
    loaded: false,
    error: "",
    selectedId: null,
    announcement: "",
    gen: 0,
    rev: 0,
  };
}

// Merge a fresh page into the state, preserving the selection.
// The page is truth for the range it covers; older threads that were
// loaded before stay unless there is a gap (more new threads than fit
// on a page).
function mergeThreads(state, page) {
  const { waiting, recent, next } = page;
  const inPage = new Set([...(waiting || []), ...(recent || [])].map((t) => t.id));
  const oldestInRecent = recent && recent.length ? Math.min(...recent.map((t) => t.id)) : 0;

  // Keep older threads that were loaded before and are not in the new page.
  let older = state.threads.filter((t) => t.id < oldestInRecent && !inPage.has(t.id));

  // More new threads than fit on a page: gap before the older ones.
  const gap = older.length > 0 && !state.threads.some((t) => t.id >= oldestInRecent);
  if (gap) older = [];

  return {
    threads: [...recent, ...older],
    waiting: waiting || [],
    more: !!next,
    next,
  };
}

// Move a thread between waiting and recent lists based on its state.
// Returns the updated state.
function updateThreadPosition(state, thread) {
  const wasWaiting = state.waiting.some((t) => t.id === thread.id);
  const isWaiting = thread.state === "asking";

  if (wasWaiting && !isWaiting) {
    // Thread was in waiting, now belongs in recent.
    // If it's not already in threads, add it.
    const alreadyInThreads = state.threads.some((t) => t.id === thread.id);
    if (!alreadyInThreads) {
      // Insert in the correct position (newest first, by updatedAt then id).
      const threads = [...state.threads];
      const idx = threads.findIndex((t) => t.id < thread.id);
      if (idx === -1) threads.push(thread);
      else threads.splice(idx, 0, thread);
      return {
        ...state,
        threads,
        waiting: state.waiting.filter((t) => t.id !== thread.id),
      };
    }
    return {
      ...state,
      threads: state.threads.map((t) => t.id === thread.id ? thread : t),
      waiting: state.waiting.filter((t) => t.id !== thread.id),
    };
  }

  if (!wasWaiting && isWaiting) {
    // Thread moved from recent to waiting.
    return {
      ...state,
      waiting: [thread, ...state.waiting.filter((t) => t.id !== thread.id)],
      threads: state.threads.filter((t) => t.id !== thread.id),
    };
  }

  // Same position, just update the thread data.
  if (wasWaiting) {
    return {
      ...state,
      waiting: state.waiting.map((t) => t.id === thread.id ? thread : t),
    };
  }
  return {
    ...state,
    threads: state.threads.map((t) => t.id === thread.id ? thread : t),
  };
}

// Screen reader announcement for new or changed entries.
export function threadsAnnouncement(state, page) {
  if (!state.loaded) return "";
  const newestWaiting = (page.waiting || []).filter((t) => !state.waiting.some((s) => s.id === t.id));
  if (newestWaiting.length > 1) return `${newestWaiting.length} new questions`;
  if (newestWaiting.length === 1) return `New question from ${newestWaiting[0].agentName}`;
  return "";
}

export function threadsReducer(state, action) {
  // Answers to requests carry the gen and rev they were made with.
  if (action.gen !== undefined && action.gen !== state.gen) return state;
  if (action.rev !== undefined && action.rev !== state.rev) return state;

  switch (action.type) {
    case "show": // another agent filter
      return {
        ...createThreadsState(action.agent ?? state.agent),
        gen: state.gen + 1,
        rev: state.rev + 1,
      };

    case "page": // the newest page, first load and refresh
      return {
        ...state,
        ...mergeThreads(state, action.page),
        loaded: true,
        error: "",
        announcement: threadsAnnouncement(state, action.page),
      };

    case "older": { // load more recent threads (append at bottom)
      const { waiting: _w, recent, next } = action.page;
      const known = new Set(state.threads.map((t) => t.id));
      const added = recent.filter((t) => !known.has(t.id));
      return {
        ...state,
        threads: [...state.threads, ...added],
        more: !!next,
        next,
        error: "",
      };
    }

    case "failed":
      return { ...state, loaded: true, error: action.error };

    case "thread": // update a single thread
      return { ...state, ...updateThreadPosition(state, action.thread) };

    case "select":
      return { ...state, selectedId: action.id };

    case "deselect":
      return { ...state, selectedId: null };

    default:
      return state;
  }
}

// All visible threads in list order: waiting first (oldest first),
// then recent (newest first).
export function allThreads(state) {
  return [...state.waiting, ...state.threads];
}

// The thread with the given ID, from either list.
export function findThread(state, id) {
  return state.waiting.find((t) => t.id === id)
    || state.threads.find((t) => t.id === id)
    || null;
}

// The oldest thread ID for "load more" cursor.
export function oldestRecentId(state) {
  return state.threads.length > 0 ? state.threads[state.threads.length - 1].id : 0;
}
