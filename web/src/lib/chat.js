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

// What to show when the current Chat list has no rows. A filtered list keeps
// the existing short empty message; otherwise guide the user to setup or test.
export function chatEmptyState({ agentsWithChat = 0, hasQuestions = false, agentFilter = "" } = {}) {
  if (agentFilter || hasQuestions) return "default";
  return agentsWithChat > 0 ? "test" : "setup";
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
    if (q.status === "open") {
      counts.set(q.agentId, (counts.get(q.agentId) || 0) + 1);
    }
  }
  return counts;
}

// --- Page state ---
//
// tab        "open" (Waiting for you) or "all"
// agent      agent ID of the filter, "" for all agents
// gen        grows when the tab or the agent changes: answers to requests
//            made before that are for another list
// rev        grows with every change made here (answer, dismissal): a refresh
//            requested before it would bring back the old state
// questions  what the server returned, newest first
// pinned     questions that stay visible in "open" although they no longer are
// conflicts  questions somebody else answered while the user was typing
// drafts     typed answers, kept until they are sent

export const PAGE_SIZE = 50;

export function createChatState(agent = "") {
  return {
    tab: "open", agent, gen: 0, rev: 0,
    questions: [], more: false, loaded: false, error: "", announcement: "",
    pinned: {}, conflicts: {}, drafts: {},
  };
}

const newestFirst = (a, b) => b.id - a.id;
const without = (obj, id) => { const next = { ...obj }; delete next[id]; return next; };
const hasDraft = (state, id) => !!(state.drafts[id] || "").trim();

// The questions to show, in the order of the tab.
export function visibleQuestions(state) {
  if (state.tab === "all") return state.questions;
  return state.questions.filter((q) => q.status === "open" || state.pinned[q.id]).reverse();
}

// The number to pass as `before` to get the next older page.
export function oldestLoaded(state) {
  const listed = state.tab === "all" ? state.questions : state.questions.filter((q) => !state.pinned[q.id]);
  return listed.length ? listed[listed.length - 1].id : 0;
}

function replaceQuestion(state, question) {
  return state.questions.map((q) => (q.id === question.id ? question : q));
}

// Merges the newest page into the list. The page is the truth for the range
// it covers; older questions that were loaded before stay.
function mergeNewestPage(state, page, more) {
  const inPage = new Set(page.map((q) => q.id));
  const oldestInPage = more && page.length ? Math.min(...inPage) : 0;
  let older = state.questions.filter((q) => q.id < oldestInPage);
  // More new questions than fit on a page: there's a gap before the older
  // ones, so start over from this page.
  const gap = older.length > 0 && !state.questions.some((q) => q.id >= oldestInPage);
  if (gap) older = older.filter((q) => state.pinned[q.id] || hasDraft(state, q.id));

  // In "open", a question that isn't in the page any more was answered or
  // dismissed elsewhere. Keep its card if the user is typing in it or has
  // just dealt with it.
  const gone = state.tab === "open"
    ? state.questions.filter((q) => q.id >= oldestInPage && !inPage.has(q.id) && (state.pinned[q.id] || hasDraft(state, q.id)))
    : [];
  const pinned = { ...state.pinned };
  for (const q of gone) pinned[q.id] = true;
  return {
    questions: [...page, ...gone, ...older].sort(newestFirst),
    more: older.some((q) => !pinned[q.id]) && !gap ? state.more : more,
    pinned,
  };
}

function announce(state, page) {
  if (!state.loaded) return "";
  const newest = state.questions.length ? state.questions[0].id : 0;
  const fresh = page.filter((q) => q.id > newest && q.status === "open");
  if (!fresh.length) return state.announcement;
  if (fresh.length > 1) return `${fresh.length} new questions`;
  return `New question ${fresh[0].id} from ${fresh[0].agentName}`;
}

export function chatReducer(state, action) {
  // Answers to requests carry the gen and rev they were made with.
  if (action.gen !== undefined && action.gen !== state.gen) return state;
  if (action.rev !== undefined && action.rev !== state.rev) return state;

  switch (action.type) {
    case "show": // another tab or agent
      return {
        ...createChatState(action.agent ?? state.agent),
        tab: action.tab ?? state.tab,
        gen: state.gen + 1, rev: state.rev + 1, drafts: state.drafts,
      };
    case "page": // the newest page, on the first load and on every refresh
      return {
        ...state, ...mergeNewestPage(state, action.questions, action.more),
        loaded: true, error: "", announcement: announce(state, action.questions),
      };
    case "older": {
      const known = new Set(state.questions.map((q) => q.id));
      const added = action.questions.filter((q) => !known.has(q.id));
      return { ...state, questions: [...state.questions, ...added].sort(newestFirst), more: action.more, error: "" };
    }
    case "failed": // loading failed: keep what's there
      return { ...state, loaded: true, error: action.error };
    case "draft":
      return { ...state, drafts: action.text ? { ...state.drafts, [action.id]: action.text } : without(state.drafts, action.id) };
    case "question": // the current state of one question
      return { ...state, questions: replaceQuestion(state, action.question) };
    case "answered":
      return {
        ...state, rev: state.rev + 1, questions: replaceQuestion(state, action.question),
        pinned: { ...state.pinned, [action.question.id]: true },
        drafts: without(state.drafts, action.question.id),
      };
    case "conflict": // somebody else was faster: keep the typed text
      return {
        ...state, rev: state.rev + 1, questions: replaceQuestion(state, action.question),
        pinned: { ...state.pinned, [action.question.id]: true },
        conflicts: { ...state.conflicts, [action.question.id]: true },
      };
    case "dismissed":
      return {
        ...state, rev: state.rev + 1, questions: replaceQuestion(state, action.question),
        pinned: without(state.pinned, action.question.id), drafts: without(state.drafts, action.question.id),
      };
    case "hide": // the user is done with a finished card
      return {
        ...state,
        pinned: without(state.pinned, action.id), conflicts: without(state.conflicts, action.id),
        drafts: without(state.drafts, action.id),
      };
    default:
      return state;
  }
}
