// The list on the Chat page: conversations, questions from terminals and
// tasks, and notes. Pure functions, no React. The types are in
// internal/chatapi/conversations.go.

// Conversations and questions are numbered separately, so an ID alone doesn't
// identify an entry. Notes are numbered with the questions.
export function threadKey(thread) {
  return `${thread.kind === "conversation" ? "conversation" : "question"}-${thread.id}`;
}

// The label of an entry in the list and its tone, or null for none.
export function threadTag(thread) {
  if (thread.kind === "note") return null;
  switch (thread.state) {
    case "asking": return { text: "Waiting for you", tone: "accent" };
    case "asking-agent": return thread.between
      ? { text: thread.between.to?.agentName ? `Waiting for ${thread.between.to.agentName}` : "Waiting for a teammate", tone: "" }
      : { text: "Waiting for you", tone: "accent" };
    case "paused": return { text: "Waiting for you", tone: "accent" };
    case "working": return { text: "Working", tone: "info" };
    case "waiting": return { text: "Waiting for the agent", tone: "" };
    case "rejected": return { text: "Not delivered", tone: "danger" };
    case "failed": return thread.kind === "question"
      ? { text: "Not delivered", tone: "danger" }
      : { text: "Failed", tone: "danger" };
    case "done":
      if (thread.questionStatus === "answered") return { text: "Answered", tone: "success" };
      if (thread.questionStatus === "closed") return { text: "Dismissed", tone: "" };
      return null;
    default: return null;
  }
}

// Whether an entry should go in the waiting (left panel top section) list.
export function isInWaiting(thread) {
  return thread.state === "asking" || (thread.state === "asking-agent" && !thread.between) || thread.state === "paused";
}

// --- List state ---
//
// agent    agent ID of the filter, "" for all agents
// waiting  entries with an open question, the oldest question first
// recent   all others, last changed first
// next     cursor for the next older page, "" when there is none
// gen      grows when the filter changes: answers to requests made before
//          that are for another list
// rev      grows with every change made here: a refresh requested before it
//          would bring back the old state
//
// The open entry is in the URL, so a refresh can't change it.

export const PAGE_SIZE = 50;

export function createThreadsState(agent = "", team = "") {
  return { agent, team, gen: 0, rev: 0, waiting: [], recent: [], next: "", loaded: false, error: "", announcement: "" };
}

// Times have a varying number of decimals, so their text doesn't sort.
const time = (thread) => Date.parse(thread.updatedAt);
const newestFirst = (a, b) => time(b) - time(a) || b.id - a.id;
const keys = (threads) => new Set(threads.map(threadKey));

// The page is the truth for the range it covers. Entries further down that
// were loaded before stay, with their cursor.
function mergeNewestPage(state, page) {
  const waiting = page.waiting || [];
  const recent = page.recent || [];
  const next = page.next || "";
  if (!next || !recent.length) return { waiting, recent, next };
  const last = time(recent[recent.length - 1]);
  const inPage = keys([...waiting, ...recent]);
  const older = state.recent.filter((t) => time(t) <= last && !inPage.has(threadKey(t)));
  // If nothing that was loaded reaches into the page, there may be entries in
  // between: start over from this page.
  const overlaps = state.recent.some((t) => time(t) >= last);
  if (!older.length || !overlaps) return { waiting, recent, next };
  return { waiting, recent: [...recent, ...older], next: state.next };
}

function announce(state, page) {
  if (!state.loaded) return "";
  const known = keys(state.waiting);
  const fresh = (page.waiting || []).filter((t) => !known.has(threadKey(t)));
  if (!fresh.length) return state.announcement;
  if (fresh.some((t) => t.state === "paused" && t.between)) return "A conversation between agents is paused and waiting for you";
  const ownerQuestions = fresh.filter((t) => !t.between && t.state === "asking");
  if (!ownerQuestions.length) return state.announcement;
  return ownerQuestions.length > 1 ? `${ownerQuestions.length} new questions` : `New question from ${ownerQuestions[0].agentName}`;
}

const without = (threads, key) => threads.filter((t) => threadKey(t) !== key);

export function threadsReducer(state, action) {
  if (action.gen !== undefined && action.gen !== state.gen) return state;
  if (action.rev !== undefined && action.rev !== state.rev) return state;

  switch (action.type) {
    case "show": // another agent
      return { ...createThreadsState(action.agent || "", action.team || ""), gen: state.gen + 1, rev: state.rev + 1 };
    case "page": // the newest page, on the first load and on every refresh
      return {
        ...state, ...mergeNewestPage(state, action.page),
        loaded: true, error: "", announcement: announce(state, action.page),
      };
    case "older": { // the page after `action.before`
      if (action.before !== state.next) return state; // the list started over meanwhile
      const known = keys([...state.waiting, ...state.recent]);
      const added = (action.page.recent || []).filter((t) => !known.has(threadKey(t)));
      return { ...state, recent: [...state.recent, ...added], next: action.page.next || "", error: "" };
    }
    case "failed": // loading failed: keep what's there
      return { ...state, loaded: true, error: action.error };
    case "changed": { // the user did something to this entry, or started it
      const { thread } = action;
      if (state.agent && thread.agentId !== state.agent && thread.between?.from?.agentId !== state.agent && thread.between?.to?.agentId !== state.agent) return state;
      const key = threadKey(thread);
      const waiting = without(state.waiting, key);
      const recent = without(state.recent, key);
      const waitingState = isInWaiting(thread);
      return {
        ...state, rev: state.rev + 1,
        waiting: waitingState ? [...waiting, thread].sort((a, b) => newestFirst(b, a)) : waiting,
        recent: waitingState ? recent : [...recent, thread].sort(newestFirst),
      };
    }
    case "deleted":
      return { ...state, rev: state.rev + 1, waiting: without(state.waiting, action.key), recent: without(state.recent, action.key) };
    default:
      return state;
  }
}

export function findThread(state, key) {
  return [...state.waiting, ...state.recent].find((t) => threadKey(t) === key) || null;
}
