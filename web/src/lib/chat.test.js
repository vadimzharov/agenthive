import { test } from "node:test";
import assert from "node:assert/strict";
import {
  statusLabel,
  kindLabel,
  deliveryLabel,
  questionState,
  sortOldestFirst,
  sortNewestFirst,
  countOpen,
  channelLabel,
  chatReducer,
  createChatState,
} from "./chat.js";

// --- statusLabel ---

test("statusLabel: open", () => {
  assert.equal(statusLabel("open"), "Open");
});

test("statusLabel: answered", () => {
  assert.equal(statusLabel("answered"), "Answered");
});

test("statusLabel: closed", () => {
  assert.equal(statusLabel("closed"), "Closed");
});

test("statusLabel: note", () => {
  assert.equal(statusLabel("note"), "Note");
});

test("statusLabel: unknown returns raw value", () => {
  assert.equal(statusLabel("mysterious"), "mysterious");
});

test("statusLabel: empty string", () => {
  assert.equal(statusLabel(""), "Unknown");
});

// --- kindLabel ---

test("kindLabel: question", () => {
  assert.equal(kindLabel("question"), "Question");
});

test("kindLabel: note", () => {
  assert.equal(kindLabel("note"), "Note");
});

test("kindLabel: unknown", () => {
  assert.equal(kindLabel("mystery"), "mystery");
});

// --- deliveryLabel ---

test("deliveryLabel: none returns empty", () => {
  assert.equal(deliveryLabel("none"), "");
});

test("deliveryLabel: pending with detail", () => {
  assert.equal(deliveryLabel("pending", "Pod is restarting"), "Waiting for the agent: Pod is restarting");
});

test("deliveryLabel: pending without detail", () => {
  assert.equal(deliveryLabel("pending"), "Waiting for the agent");
});

test("deliveryLabel: delivered", () => {
  assert.equal(deliveryLabel("delivered"), "Delivered to the agent");
});

test("deliveryLabel: failed with detail", () => {
  assert.equal(deliveryLabel("failed", "Session not found"), "Couldn't be delivered: Session not found");
});

test("deliveryLabel: failed without detail", () => {
  assert.equal(deliveryLabel("failed"), "Couldn't be delivered");
});

// --- questionState ---

test("questionState: returns status", () => {
  assert.equal(questionState({ status: "open" }), "open");
});

test("questionState: defaults to open", () => {
  assert.equal(questionState({}), "open");
});

// --- sortOldestFirst ---

test("sortOldestFirst: ascending by id", () => {
  const list = [{ id: 3 }, { id: 1 }, { id: 2 }];
  list.sort(sortOldestFirst);
  assert.deepEqual(list.map((q) => q.id), [1, 2, 3]);
});

// --- sortNewestFirst ---

test("sortNewestFirst: descending by id", () => {
  const list = [{ id: 3 }, { id: 1 }, { id: 2 }];
  list.sort(sortNewestFirst);
  assert.deepEqual(list.map((q) => q.id), [3, 2, 1]);
});

// --- countOpen ---

test("countOpen: counts open questions", () => {
  const questions = [
    { status: "open" },
    { status: "answered" },
    { status: "open" },
    { status: "closed" },
  ];
  assert.equal(countOpen(questions), 2);
});

test("countOpen: zero when none open", () => {
  assert.equal(countOpen([{ status: "answered" }, { status: "closed" }]), 0);
});

test("countOpen: empty list", () => {
  assert.equal(countOpen([]), 0);
});

// --- channelLabel ---

test("channelLabel: web", () => {
  assert.equal(channelLabel("web"), "Web");
});

test("channelLabel: telegram", () => {
  assert.equal(channelLabel("telegram"), "Telegram");
});

test("channelLabel: unknown", () => {
  assert.equal(channelLabel("slack"), "slack");
});

test("channelLabel: empty", () => {
  assert.equal(channelLabel(""), "Unknown");
});

// --- createChatState ---

test("createChatState: defaults to open view", () => {
  const s = createChatState();
  assert.equal(s.view, "open");
  assert.equal(s.loaded, false);
  assert.equal(s.questions.length, 0);
  assert.equal(s.loadingError, null);
  assert.equal(s.serverMinId, null);
  assert.equal(s.serverMore, false);
  assert.equal(s.requestId, 0);
});

test("createChatState: accepts view", () => {
  const s = createChatState("all");
  assert.equal(s.view, "all");
});

// --- chatReducer: INIT_LOAD ---

test("INIT_LOAD: sets loaded=true and sorts open view oldest first", () => {
  const s = createChatState("open");
  const next = chatReducer(s, {
    type: "INIT_LOAD",
    questions: [{ id: 3 }, { id: 1 }, { id: 2 }],
    more: false,
  });
  assert.equal(next.loaded, true);
  assert.deepEqual(next.questions.map((q) => q.id), [1, 2, 3]);
  assert.equal(next.loadingError, null);
  assert.equal(next.serverMinId, 1);
  assert.equal(next.requestId, 1);
});

test("INIT_LOAD: sorts all view newest first", () => {
  const s = createChatState("all");
  const next = chatReducer(s, {
    type: "INIT_LOAD",
    questions: [{ id: 1 }, { id: 3 }, { id: 2 }],
    more: true,
  });
  assert.deepEqual(next.questions.map((q) => q.id), [3, 2, 1]);
  assert.equal(next.serverMore, true);
});

test("INIT_LOAD: empty questions", () => {
  const s = createChatState("open");
  const next = chatReducer(s, {
    type: "INIT_LOAD",
    questions: [],
    more: false,
  });
  assert.equal(next.loaded, true);
  assert.equal(next.questions.length, 0);
  assert.equal(next.serverMinId, null);
});

// --- chatReducer: INIT_LOAD_ERROR ---

test("INIT_LOAD_ERROR: sets loaded and error", () => {
  const s = createChatState();
  const next = chatReducer(s, {
    type: "INIT_LOAD_ERROR",
    error: "Network error",
  });
  assert.equal(next.loaded, true);
  assert.equal(next.loadingError, "Network error");
});

// --- chatReducer: REFRESH (items 3, 5, 6) ---

test("REFRESH open view: replaces questions entirely (server is truth)", () => {
  const s = createChatState("open");
  s.questions = [{ id: 1, status: "open" }, { id: 2, status: "open" }];
  s.loaded = true;
  s.requestId = 1;
  // Server says question 2 is now answered — it should disappear from open view.
  const next = chatReducer(s, {
    type: "REFRESH",
    questions: [{ id: 1, status: "open" }],
    more: false,
  });
  assert.equal(next.questions.length, 1);
  assert.equal(next.questions[0].id, 1);
  assert.equal(next.questions[0].status, "open");
  assert.equal(next.requestId, 2);
});

test("REFRESH all view: merges, keeps older loaded questions", () => {
  const s = createChatState("all");
  s.questions = [{ id: 1, status: "answered" }, { id: 2, status: "answered" }];
  s.loaded = true;
  s.requestId = 1;
  // Server returns newest page: id 3 (new) and id 2 (updated).
  const next = chatReducer(s, {
    type: "REFRESH",
    questions: [{ id: 3, status: "open" }, { id: 2, status: "answered" }],
    more: false,
  });
  // Should have all three, newest first.
  assert.deepEqual(next.questions.map((q) => q.id), [3, 2, 1]);
});

test("REFRESH: ignores stale response (requestId still increments)", () => {
  const s = createChatState("open");
  s.questions = [{ id: 1 }];
  s.loaded = true;
  s.requestId = 5;
  const next = chatReducer(s, {
    type: "REFRESH",
    questions: [{ id: 1 }],
    more: false,
  });
  // The reducer can't know it's stale — the component checks requestId.
  // But the reducer always increments requestId so the component can detect.
  assert.equal(next.requestId, 6);
});

test("REFRESH: announces new open questions", () => {
  const s = createChatState("all");
  s.questions = [{ id: 1, status: "open", agentName: "agent-a" }];
  s.loaded = true;
  s.requestId = 1;
  const next = chatReducer(s, {
    type: "REFRESH",
    questions: [{ id: 2, status: "open", agentName: "agent-b" }, { id: 1 }],
    more: false,
  });
  assert.ok(next.newAnnouncement?.includes("agent-b"));
});

test("REFRESH: no announcement for answered-only updates", () => {
  const s = createChatState("all");
  s.questions = [{ id: 1, status: "open" }];
  s.loaded = true;
  s.requestId = 1;
  const next = chatReducer(s, {
    type: "REFRESH",
    questions: [{ id: 1, status: "answered" }],
    more: false,
  });
  assert.equal(next.newAnnouncement, null);
});

// --- chatReducer: LOAD_MORE (item 4) ---

test("LOAD_MORE: appends older questions", () => {
  const s = createChatState("all");
  s.questions = [{ id: 5 }, { id: 4 }, { id: 3 }];
  s.loaded = true;
  s.serverMinId = 3;
  s.requestId = 1;
  const next = chatReducer(s, {
    type: "LOAD_MORE",
    questions: [{ id: 2 }, { id: 1 }],
    more: true,
  });
  assert.deepEqual(next.questions.map((q) => q.id), [5, 4, 3, 2, 1]);
  assert.equal(next.serverMinId, 1);
  assert.equal(next.serverMore, true);
});

test("LOAD_MORE_ERROR: sets error", () => {
  const s = createChatState("all");
  s.loaded = true;
  const next = chatReducer(s, {
    type: "LOAD_MORE_ERROR",
    error: "Too many requests",
  });
  assert.equal(next.loadingError, "Too many requests");
});

// --- chatReducer: ANSWERED_LOCALLY ---

test("ANSWERED_LOCALLY: marks question as answered", () => {
  const s = createChatState("open");
  s.questions = [{ id: 1, status: "open" }];
  s.requestId = 1;
  const next = chatReducer(s, {
    type: "ANSWERED_LOCALLY",
    questionId: 1,
    answer: { text: "yes", by: "me", channel: "web", at: "now" },
  });
  assert.equal(next.questions[0].status, "answered");
  assert.equal(next.questions[0].answer.text, "yes");
});

// --- chatReducer: ANSWER_CONFLICT (item 7) ---

test("ANSWER_CONFLICT: shows winning answer from err.body", () => {
  const s = createChatState("open");
  s.questions = [{ id: 1, status: "open" }];
  s.requestId = 1;
  // This is what err.body.question.answer looks like from the server.
  const next = chatReducer(s, {
    type: "ANSWER_CONFLICT",
    questionId: 1,
    winningAnswer: { text: "other answer", by: "alice", channel: "web", at: "2024-01-01" },
  });
  assert.equal(next.questions[0].status, "answered");
  assert.equal(next.questions[0].answer.text, "other answer");
  assert.equal(next.questions[0].conflict, true);
});

// --- chatReducer: DISMISSED_LOCALLY ---

test("DISMISSED_LOCALLY: marks question as closed", () => {
  const s = createChatState("open");
  s.questions = [{ id: 1, status: "open" }];
  s.requestId = 1;
  const next = chatReducer(s, {
    type: "DISMISSED_LOCALLY",
    questionId: 1,
  });
  assert.equal(next.questions[0].status, "closed");
});

// --- chatReducer: VIEW_CHANGED (item 6) ---

test("VIEW_CHANGED: resets questions and increments requestId", () => {
  const s = createChatState("open");
  s.questions = [{ id: 1 }];
  s.loaded = true;
  s.requestId = 3;
  const next = chatReducer(s, {
    type: "VIEW_CHANGED",
    view: "all",
  });
  assert.equal(next.view, "all");
  assert.equal(next.questions.length, 0);
  assert.equal(next.loaded, false);
  assert.equal(next.requestId, 4);
});

// --- chatReducer: CLEAR_ANNOUNCEMENT ---

test("CLEAR_ANNOUNCEMENT: clears the announcement", () => {
  const s = createChatState();
  s.newAnnouncement = "New question from agent-a";
  const next = chatReducer(s, { type: "CLEAR_ANNOUNCEMENT" });
  assert.equal(next.newAnnouncement, null);
});
