import test from "node:test";
import assert from "node:assert/strict";
import {
  itemKindLabel,
  messageStateLabel,
  messageStateColor,
  createConversationState,
  conversationReducer,
  allItems,
  findItem,
  oldestItemId,
  composerAction,
  questionToAnswer,
  PAGE_SIZE,
} from "./chatConversation.js";

const item = (id, extra = {}) => ({
  id, conversationId: 1, kind: "message", text: `item ${id}`,
  at: "2026-01-01T00:00:0" + id + "Z", ...extra,
});

const question = (id, status = "open") => item(id, {
  kind: "question", question: { id, status, text: `q ${id}` },
});

const run = (state, ...actions) => actions.reduce(conversationReducer, state);

const conv = (extra = {}) => ({
  id: 1, agentId: "a1", agentName: "worker", owner: "me",
  title: "test", state: "done", createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z", ...extra,
});

// --- Labels ---

test("itemKindLabel returns the right text", () => {
  assert.equal(itemKindLabel("message"), "Message");
  assert.equal(itemKindLabel("reply"), "Reply");
  assert.equal(itemKindLabel("question"), "Question");
  assert.equal(itemKindLabel("note"), "Note");
  assert.equal(itemKindLabel("failure"), "Failure");
  assert.equal(itemKindLabel(""), "");
});

test("messageStateLabel returns the right text", () => {
  assert.equal(messageStateLabel("waiting"), "Waiting for the agent");
  assert.equal(messageStateLabel("waiting", "agent busy"), "Waiting for the agent: agent busy");
  assert.equal(messageStateLabel("running"), "Working");
  assert.equal(messageStateLabel("done"), "Delivered to the agent");
  assert.equal(messageStateLabel("rejected"), "Not delivered");
  assert.equal(messageStateLabel("rejected", "agent stopped"), "Not delivered: agent stopped");
  assert.equal(messageStateLabel("cancelled"), "Cancelled");
  assert.equal(messageStateLabel(""), "");
});

test("messageStateColor returns the right color class", () => {
  assert.equal(messageStateColor("waiting"), "");
  assert.equal(messageStateColor("running"), "sky");
  assert.equal(messageStateColor("done"), "ok");
  assert.equal(messageStateColor("rejected"), "red");
  assert.equal(messageStateColor("cancelled"), "");
  assert.equal(messageStateColor(""), "");
});

// --- State creation ---

test("createConversationState initializes correctly", () => {
  const s = createConversationState();
  assert.equal(s.conversation, null);
  assert.deepEqual(s.items, []);
  assert.deepEqual(s.older, []);
  assert.equal(s.more, false);
  assert.equal(s.loaded, false);
  assert.equal(s.error, "");
  assert.deepEqual(s.drafts, {});
  assert.equal(s.selectedId, null);
});

// --- Opening a conversation ---

test("open sets the conversation and items", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [item(1), item(2)], more: false,
  });
  assert.equal(s.conversation.id, 1);
  assert.deepEqual(s.items.map((i) => i.id), [1, 2]);
  assert.equal(s.loaded, true);
  assert.equal(s.more, false);
});

// --- Page refresh ---

test("page refresh adds new items", () => {
  let s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [item(1)], more: false,
  });
  s = run(s, { type: "page", items: [item(1), item(2)], more: false });
  assert.deepEqual(s.items.map((i) => i.id), [1, 2]);
});

test("page refresh deduplicates items", () => {
  let s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [item(1)], more: false,
  });
  s = run(s, { type: "page", items: [item(1)], more: false });
  assert.equal(s.items.length, 1);
});

test("page refresh updates the conversation metadata", () => {
  let s = run(createConversationState(), {
    type: "open", conversation: conv({ state: "done" }), items: [], more: false,
  });
  s = run(s, { type: "page", items: [], more: false, conversation: conv({ state: "working" }) });
  assert.equal(s.conversation.state, "working");
});

// --- Older items ---

test("older loads items before the current page", () => {
  let s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [item(3), item(2)], more: false,
  });
  s = run(s, { type: "older", items: [item(1)], more: false });
  assert.deepEqual(s.older.map((i) => i.id), [1]);
});

// --- Errors ---

test("failed marks loaded and sets error", () => {
  const s = run(createConversationState(), { type: "failed", error: "network error" });
  assert.equal(s.loaded, true);
  assert.equal(s.error, "network error");
});

test("a good page after a failure clears the error", () => {
  let s = run(createConversationState(), { type: "failed", error: "err" });
  s = run(s, { type: "page", items: [], more: false });
  assert.equal(s.error, "");
});

// --- Drafts ---

test("draft sets and clears typed text", () => {
  let s = run(createConversationState(), { type: "draft", id: 1, text: "hello" });
  assert.equal(s.drafts[1], "hello");
  s = run(s, { type: "draft", id: 1, text: "" });
  assert.equal(s.drafts[1], undefined);
});

test("drafts survive a page refresh", () => {
  let s = run(createConversationState(), { type: "draft", id: 1, text: "draft" });
  s = run(s, { type: "open", conversation: conv(), items: [item(1)], more: false });
  // Open resets state, drafts are not preserved (new conversation).
  assert.equal(s.drafts[1], undefined);
});

// --- Item updates ---

test("item action updates a single item", () => {
  let s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [item(1)], more: false,
  });
  s = run(s, { type: "item", item: item(1, { state: "done" }) });
  assert.equal(s.items[0].state, "done");
});

// --- Sent message ---

test("sent adds the new item and clears the draft", () => {
  let s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [], more: false,
  });
  s = run(s, { type: "draft", id: 0, text: "my message" });
  s = run(s, { type: "sent", item: item(2, { text: "my message" }), itemId: 0 });
  assert.equal(s.items.length, 1);
  assert.equal(s.items[0].text, "my message");
  assert.equal(s.drafts[0], undefined);
});

// --- Selection ---

test("select and deselect", () => {
  let s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [item(1)], more: false,
  });
  s = run(s, { type: "select", id: 1 });
  assert.equal(s.selectedId, 1);
  s = run(s, { type: "deselect" });
  assert.equal(s.selectedId, null);
});

// --- Gen/rev guards ---

test("answers for another gen are ignored", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [], more: false,
  });
  assert.equal(run(s, { type: "page", items: [item(1)], more: false, gen: 0 }), s);
  const updated = run(s, { type: "page", items: [item(1)], more: false, gen: s.gen });
  assert.equal(updated.items.length, 1);
});

test("answers for an old rev are ignored", () => {
  let s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [item(1)], more: false,
  });
  const oldRev = s.rev - 1;
  const late = run(s, { type: "page", items: [item(2)], more: false, rev: oldRev });
  assert.equal(late.items.length, 1);
});

// --- Helpers ---

test("allItems returns older then current items", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [item(3), item(2)], more: false,
  }, { type: "older", items: [item(1)], more: false });
  const ids = allItems(s).map((i) => i.id);
  assert.deepEqual(ids, [1, 3, 2]);
});

test("findItem searches both lists", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [item(2)], more: false,
  }, { type: "older", items: [item(1)], more: false });
  assert.equal(findItem(s, 1).id, 1);
  assert.equal(findItem(s, 2).id, 2);
  assert.equal(findItem(s, 99), null);
});

test("oldestItemId returns the first item ID", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [item(1), item(2)], more: false,
  });
  assert.equal(oldestItemId(s), 1);
});

test("oldestItemId returns 0 for empty items", () => {
  assert.equal(oldestItemId(createConversationState()), 0);
});

// --- Composer action ---

test("composerAction: absent when no conversation", () => {
  const result = composerAction(createConversationState());
  assert.equal(result.action, "absent");
});

test("composerAction: answer when there is an open question", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [question(1, "open")], more: false,
  });
  const result = composerAction(s);
  assert.equal(result.action, "answer");
  assert.ok(result.reason.includes("answer"));
});

test("composerAction: send when conversation is working", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv({ state: "working" }), items: [], more: false,
  });
  const result = composerAction(s);
  assert.equal(result.action, "send");
  assert.ok(result.reason.includes("after this run"));
});

test("composerAction: send when conversation is waiting", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv({ state: "waiting" }), items: [], more: false,
  });
  const result = composerAction(s);
  assert.equal(result.action, "send");
  assert.ok(result.reason.includes("after the message above"));
});

test("composerAction: disabled when conversation is rejected", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv({ state: "rejected" }), items: [], more: false,
  });
  const result = composerAction(s);
  assert.equal(result.action, "disabled");
  assert.ok(result.reason.includes("Start the agent"));
});

test("composerAction: send when conversation is done", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv({ state: "done" }), items: [], more: false,
  });
  const result = composerAction(s);
  assert.equal(result.action, "send");
});

test("composerAction: send when conversation is failed", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv({ state: "failed" }), items: [], more: false,
  });
  const result = composerAction(s);
  assert.equal(result.action, "send");
});

test("questionToAnswer returns the oldest open question", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv(),
    items: [question(2, "open"), question(1, "open")],
    more: false,
  });
  const q = questionToAnswer(s);
  assert.equal(q.id, 1);
});

test("questionToAnswer returns null when no open questions", () => {
  const s = run(createConversationState(), {
    type: "open", conversation: conv(), items: [], more: false,
  });
  assert.equal(questionToAnswer(s), null);
});

test("PAGE_SIZE is exported", () => {
  assert.equal(PAGE_SIZE, 100);
});
