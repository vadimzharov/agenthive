import test from "node:test";
import assert from "node:assert/strict";
import { channelLabel, chatEmptyState, chatReducer, createChatState, deliveryLabel, oldestLoaded, openQuestionsByAgent, telegramOffer, validHistoryDays, visibleQuestions } from "./chat.js";

const q = (id, extra = {}) => ({ id, agentId: "a1", agentName: "worker", text: `question ${id}`, status: "open", ...extra });
const answered = (id, text = "yes") => q(id, { status: "answered", answer: { text, by: "local:kim", channel: "telegram" } });
const run = (state, ...actions) => actions.reduce(chatReducer, state);
const page = (questions, more = false, extra = {}) => ({ type: "page", questions, more, ...extra });
const ids = (state) => visibleQuestions(state).map((x) => x.id);

test("labels", () => {
  assert.equal(deliveryLabel("none"), "");
  assert.equal(deliveryLabel("delivered"), "Delivered to the agent");
  assert.equal(deliveryLabel("pending", "The agent is stopped."), "Waiting for the agent: The agent is stopped.");
  assert.equal(deliveryLabel("pending"), "Waiting for the agent");
  assert.equal(deliveryLabel("failed", "no session"), "Couldn't be delivered: no session");
  assert.equal(channelLabel("web"), "Web");
  assert.equal(channelLabel("telegram"), "Telegram");
  assert.equal(channelLabel("slack"), "slack");
});

test("empty Chat guides users to add or test the capability, while history and filters keep the short message", () => {
  assert.equal(chatEmptyState({ agentsWithChat: 0 }), "setup");
  assert.equal(chatEmptyState({ agentsWithChat: 1 }), "test");
  assert.equal(chatEmptyState({ agentsWithChat: 1, hasQuestions: true }), "default");
  assert.equal(chatEmptyState({ agentsWithChat: 0, agentFilter: "agent-id" }), "default");
});

test("without a Telegram bot, admins can set it up and others are told whom to ask", () => {
  const channel = { channel: "telegram", configured: true, linked: false };
  assert.equal(telegramOffer({ channel, loaded: true, isAdmin: false }), "account");
  assert.equal(telegramOffer({ channel: null, loaded: true, isAdmin: true }), "setup");
  assert.equal(telegramOffer({ channel: null, loaded: true, isAdmin: false }), "ask-admin");
  assert.equal(telegramOffer({ channel: null, loaded: false, isAdmin: true }), "");
});

test("open shows the oldest first, all the newest first", () => {
  const s = run(createChatState(), page([q(3), q(2), q(1)]));
  assert.deepEqual(ids(s), [1, 2, 3]);
  const all = run(s, { type: "show", tab: "all" }, page([q(3), answered(2), q(1)]));
  assert.deepEqual(ids(all), [3, 2, 1]);
});

test("an empty first page counts as loaded", () => {
  const s = run(createChatState(), page([]));
  assert.equal(s.loaded, true);
  assert.deepEqual(ids(s), []);
});

test("open: a question answered elsewhere disappears", () => {
  const s = run(createChatState(), page([q(2), q(1)]), page([q(2)]));
  assert.deepEqual(ids(s), [2]);
});

test("open: a card with typed text stays when somebody else answers, with the text", () => {
  let s = run(createChatState(), page([q(2), q(1)]), { type: "draft", id: 1, text: "my answer" }, page([q(2)]));
  assert.deepEqual(ids(s), [1, 2]);
  assert.equal(s.pinned[1], true);
  s = run(s, { type: "question", question: answered(1, "theirs") }, page([q(2)]));
  assert.deepEqual(ids(s), [1, 2]);
  assert.equal(visibleQuestions(s)[0].answer.text, "theirs");
  assert.equal(s.drafts[1], "my answer");
  s = run(s, { type: "hide", id: 1 });
  assert.deepEqual(ids(s), [2]);
  assert.equal(s.drafts[1], undefined);
});

test("a refresh keeps typed text", () => {
  const s = run(createChatState(), page([q(1)]), { type: "draft", id: 1, text: "half a sen" }, page([q(2), q(1)]));
  assert.equal(s.drafts[1], "half a sen");
  assert.deepEqual(ids(s), [1, 2]);
});

test("open: my answer stays visible through refreshes, without the draft", () => {
  const s = run(createChatState(), page([q(1)]), { type: "draft", id: 1, text: "yes" }, { type: "answered", question: answered(1) }, page([]));
  assert.deepEqual(ids(s), [1]);
  assert.equal(s.drafts[1], undefined);
});

test("a conflict shows the answer that counted and keeps the typed text", () => {
  const s = run(createChatState(), page([q(1)]), { type: "draft", id: 1, text: "mine" }, { type: "conflict", question: answered(1, "theirs") }, page([]));
  assert.equal(visibleQuestions(s)[0].answer.text, "theirs");
  assert.equal(s.conflicts[1], true);
  assert.equal(s.drafts[1], "mine");
});

test("a dismissed question leaves open and shows as closed in all", () => {
  const closed = q(1, { status: "closed" });
  assert.deepEqual(ids(run(createChatState(), page([q(1)]), { type: "dismissed", question: closed })), []);
  const all = run(createChatState(), { type: "show", tab: "all" }, page([q(1)]), { type: "dismissed", question: closed });
  assert.equal(visibleQuestions(all)[0].status, "closed");
});

test("older pages load one after the other and survive a refresh", () => {
  let s = run(createChatState(), { type: "show", tab: "all" }, page([q(9), q(8)], true));
  assert.equal(oldestLoaded(s), 8);
  s = run(s, { type: "older", questions: [q(7), q(6)], more: true });
  assert.equal(oldestLoaded(s), 6);
  assert.equal(s.more, true);
  s = run(s, page([q(10), q(9)], true));
  assert.deepEqual(ids(s), [10, 9, 8, 7, 6]);
  assert.equal(oldestLoaded(s), 6);
  s = run(s, { type: "older", questions: [q(5)], more: false }, page([q(10), q(9)], true));
  assert.deepEqual(ids(s), [10, 9, 8, 7, 6, 5]);
  assert.equal(s.more, false);
});

test("more new questions than a page holds: start over instead of leaving a gap", () => {
  const s = run(createChatState(), { type: "show", tab: "all" }, page([q(2), q(1)]), page([q(9), q(8)], true));
  assert.deepEqual(ids(s), [9, 8]);
  assert.equal(s.more, true);
});

test("a pinned card doesn't move the paging position", () => {
  const s = run(createChatState(), page([q(9), q(5)], true), { type: "answered", question: answered(5) });
  assert.equal(oldestLoaded(s), 9);
});

test("answers to requests for another tab or agent are ignored", () => {
  const s = run(createChatState(), { type: "show", agent: "a2" });
  assert.equal(run(s, page([q(1)], false, { gen: 0 })), s);
  assert.equal(run(s, { type: "failed", error: "x", gen: 0 }), s);
  assert.equal(run(s, page([q(1)], false, { gen: s.gen })).questions.length, 1);
});

test("a refresh requested before an answer can't reopen the question", () => {
  const s = run(createChatState(), page([q(1)]), { type: "answered", question: answered(1) });
  const late = run(s, page([q(1)], false, { gen: s.gen, rev: s.rev - 1 }));
  assert.equal(visibleQuestions(late)[0].status, "answered");
});

test("a failed refresh keeps the list, the next good one clears the error", () => {
  let s = run(createChatState(), page([q(1)]), { type: "failed", error: "chat service is unavailable" });
  assert.deepEqual(ids(s), [1]);
  assert.equal(s.error, "chat service is unavailable");
  s = run(s, page([q(1)]));
  assert.equal(s.error, "");
});

test("typed text survives a change of tab", () => {
  const s = run(createChatState(), page([q(1)]), { type: "draft", id: 1, text: "wait" }, { type: "show", tab: "all" });
  assert.equal(s.drafts[1], "wait");
  assert.deepEqual(s.questions, []);
});

test("new questions are announced, but not the first page", () => {
  let s = run(createChatState(), page([q(1)]));
  assert.equal(s.announcement, "");
  s = run(s, page([q(2), q(1)]));
  assert.equal(s.announcement, "New question 2 from worker");
  s = run(s, page([q(4), q(3), q(2), q(1)]));
  assert.equal(s.announcement, "2 new questions");
});

test("open questions are counted per agent", () => {
  const counts = openQuestionsByAgent([q(1), q(2), q(3, { agentId: "a2" }), answered(4)]);
  assert.deepEqual([...counts], [["a1", 2], ["a2", 1]]);
  assert.equal(openQuestionsByAgent(undefined).size, 0);
});

test("history days: a whole number from 1 to 3650", () => {
  for (const ok of ["1", "90", "3650"]) assert.equal(validHistoryDays(ok), true, ok);
  for (const bad of ["", "0", "3651", "1.5", "-1", "1e3"]) assert.equal(validHistoryDays(bad), false, bad);
});
