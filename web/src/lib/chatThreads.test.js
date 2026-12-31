import test from "node:test";
import assert from "node:assert/strict";
import { createThreadsState, findThread, isInWaiting, threadKey, threadTag, threadsReducer } from "./chatThreads.js";

// Thread n was changed at minute n: a larger number is newer.
const at = (n) => new Date(Date.UTC(2026, 0, 1, 0, n)).toISOString();
const conv = (id, extra = {}) => ({ kind: "conversation", id, agentId: "a1", agentName: "worker", title: `c${id}`, state: "done", updatedAt: at(id), ...extra });
const ask = (id, extra = {}) => ({ ...conv(id), kind: "question", state: "asking", questionStatus: "open", ...extra });
const page = (recent, next = "", waiting = []) => ({ type: "page", page: { waiting, recent, next } });
const run = (state, ...actions) => actions.reduce(threadsReducer, state);
const loaded = (...args) => run(createThreadsState(), page(...args));
const ids = (threads) => threads.map((t) => t.id);

test("a conversation and a question with the same number are two entries", () => {
  assert.notEqual(threadKey(conv(7)), threadKey(ask(7)));
  assert.equal(threadKey(ask(7)), threadKey(ask(7, { kind: "note" })));
  const s = run(loaded([conv(7)], "", [ask(7)]), { type: "deleted", key: "question-7" });
  assert.deepEqual([s.waiting.length, ids(s.recent)], [0, [7]]);
  assert.equal(findThread(s, "question-7"), null);
  assert.equal(findThread(s, "conversation-7").title, "c7");
});

test("tags", () => {
  assert.equal(threadTag(ask(1)).text, "Waiting for you");
  assert.equal(threadTag(conv(1, { state: "working" })).text, "Working");
  assert.equal(threadTag(conv(1, { state: "waiting" })).text, "Waiting for the agent");
  assert.equal(threadTag(conv(1, { state: "rejected" })).text, "Not delivered");
  assert.equal(threadTag(conv(1, { state: "failed" })).text, "Failed");
  assert.equal(threadTag(ask(1, { state: "failed", questionStatus: "answered" })).text, "Not delivered");
  assert.equal(threadTag(ask(1, { state: "done", questionStatus: "answered" })).text, "Answered");
  assert.equal(threadTag(ask(1, { state: "done", questionStatus: "closed" })).text, "Dismissed");
  assert.equal(threadTag(conv(1)), null);
  assert.equal(threadTag(ask(1, { kind: "note", state: "done", questionStatus: "note" })), null);
});

test("a refresh updates entries, and an answered question moves to Recent", () => {
  let s = loaded([conv(3, { state: "working" }), conv(1)], "", [ask(2)]);
  s = run(s, page([ask(5, { id: 2, state: "done", questionStatus: "answered" }), conv(3), conv(1)]));
  assert.deepEqual([ids(s.waiting), ids(s.recent)], [[], [2, 3, 1]]);
  assert.equal(findThread(s, "conversation-3").state, "done");
});

test("a refresh keeps the older pages and their cursor", () => {
  let s = run(loaded([conv(9), conv(8)], "to8"), { type: "older", before: "to8", page: { recent: [conv(7), conv(6)], next: "to6" } });
  assert.deepEqual([ids(s.recent), s.next], [[9, 8, 7, 6], "to6"]);
  // 6 changed: it moves up and must not be listed twice.
  s = run(s, page([conv(6, { updatedAt: at(10) }), conv(9)], "to9"));
  assert.deepEqual([ids(s.recent), s.next], [[6, 9, 8, 7], "to6"]);
});

test("a complete page replaces everything, so deleted entries go", () => {
  const s = run(loaded([conv(3), conv(2), conv(1)]), page([conv(3), conv(1)]));
  assert.deepEqual(ids(s.recent), [3, 1]);
});

test("more new entries than fit on a page: start over, and drop a late older page", () => {
  const s = run(loaded([conv(2), conv(1)], "to1"), page([conv(9), conv(8)], "to8"));
  assert.deepEqual([ids(s.recent), s.next], [[9, 8], "to8"]);
  assert.equal(run(s, { type: "older", before: "to1", page: { recent: [conv(0)] } }), s);
});

test("times with a different number of decimals sort by time", () => {
  const a = conv(1, { updatedAt: "2026-01-01T00:00:01Z" });
  const b = conv(2, { updatedAt: "2026-01-01T00:00:01.5Z" });
  assert.deepEqual(ids(run(loaded([a]), { type: "changed", thread: b }).recent), [2, 1]);
});

test("a change made here moves the entry, and an older refresh can't undo it", () => {
  const before = loaded([conv(5)], "", [ask(1), ask(3)]);
  const s = run(before, { type: "changed", thread: ask(9, { id: 1, state: "waiting", questionStatus: "answered" }) });
  assert.deepEqual([ids(s.waiting), ids(s.recent)], [[3], [1, 5]]);
  assert.equal(run(s, { ...page([conv(5)], "", [ask(1), ask(3)]), rev: before.rev }), s);
  assert.deepEqual(ids(run(s, { type: "changed", thread: ask(2) }).waiting), [2, 3]);
});

test("another agent: empty list, and answers for the old one are ignored", () => {
  const before = loaded([conv(1)], "to1");
  const s = run(before, { type: "show", agent: "a2" });
  assert.deepEqual([s.agent, s.recent, s.next, s.loaded], ["a2", [], "", false]);
  assert.equal(run(s, { ...page([conv(1)]), gen: before.gen }), s);
});

test("a failed refresh keeps the list, the next good one clears the error", () => {
  let s = run(loaded([conv(1)]), { type: "failed", error: "offline" });
  assert.deepEqual([ids(s.recent), s.error], [[1], "offline"]);
  s = run(s, page([conv(1)]));
  assert.equal(s.error, "");
});

test("new questions are announced, but not on the first load", () => {
  let s = loaded([], "", [ask(1)]);
  assert.equal(s.announcement, "");
  s = run(s, page([], "", [ask(1), ask(2)]));
  assert.equal(s.announcement, "New question from worker");
  s = run(s, page([], "", [ask(1), ask(2), ask(3), ask(4)]));
  assert.equal(s.announcement, "2 new questions");
});

test("paused conversations have their own screen reader announcement", () => {
  let s = loaded([], "", [conv(1, { state: "working" })]);
  s = run(s, page([], "", [conv(2, { state: "paused", between: {} })]));
  assert.match(s.announcement, /conversation between agents is paused/);
});

// Between-agent conversation states (#1336 part E)
test("asking-agent conversations wait for a teammate in Recent, with a neutral tag", () => {
  assert.deepEqual(threadTag(conv(1, { state: "asking-agent" })), { text: "Waiting for a teammate", tone: "" });
  assert.equal(isInWaiting(conv(1, { state: "asking-agent" })), false);
  assert.equal(threadTag(conv(1, { state: "asking-agent", between: { to: { agentName: "claude-1" } } })).text, "Waiting for claude-1");
  assert.equal(threadTag(conv(1, { state: "asking-agent", between: {} })).text, "Waiting for a teammate");
  assert.equal(threadTag(conv(1, { state: "paused" })).text, "Waiting for you");
});

test("isInWaiting: asking, asking-agent and paused are in waiting", () => {
  assert.equal(isInWaiting(conv(1, { state: "asking" })), true);
  assert.equal(isInWaiting(conv(1, { state: "asking-agent" })), false);
  assert.equal(isInWaiting(conv(1, { state: "asking-agent", between: {} })), false);
  assert.equal(isInWaiting(conv(1, { state: "paused" })), true);
  assert.equal(isInWaiting(conv(1, { state: "working" })), false);
  assert.equal(isInWaiting(conv(1, { state: "waiting" })), false);
  assert.equal(isInWaiting(conv(1, { state: "done" })), false);
});

test("paused conversation goes to waiting section on change", () => {
  const s = run(loaded([conv(1)]), { type: "changed", thread: conv(2, { state: "paused" }) });
  assert.deepEqual([ids(s.waiting), ids(s.recent)], [[2], [1]]);
});

test("asking-agent teammate conversation goes to Recent on change", () => {
  const s = run(loaded([conv(1)]), { type: "changed", thread: conv(2, { state: "asking-agent" }) });
  assert.deepEqual([ids(s.waiting), ids(s.recent)], [[], [2, 1]]);
});

test("asking from a teammate to the owner is announced", () => {
  let s = loaded([], "", [conv(1, { state: "working" })]);
  s = run(s, page([], "", [conv(2, { state: "asking", between: {} })]));
  assert.equal(s.announcement, "New question from worker");
});

test("agent filter accepts either peer and ignores unrelated changes", () => {
  const initial = { ...loaded([]), agent: "a1" };
  const betweenThread = conv(2, { between: { from: { agentId: "a1" }, to: { agentId: "a2" } } });
  const changed = run(initial, { type: "changed", thread: betweenThread });
  assert.equal(changed.recent[0].id, 2);
  assert.equal(run(initial, { type: "changed", thread: conv(3, { agentId: "a3", between: { from: { agentId: "a3" }, to: { agentId: "a2" } } }) }), initial);
});
