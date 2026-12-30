import test from "node:test";
import assert from "node:assert/strict";
import {
  threadStateLabel,
  threadStateColor,
  createThreadsState,
  threadsReducer,
  allThreads,
  findThread,
  oldestRecentId,
  threadsAnnouncement,
  PAGE_SIZE,
} from "./chatThreads.js";

const t = (id, extra = {}) => ({
  id, kind: "conversation", agentId: "a1", agentName: "worker",
  title: `thread ${id}`, state: "done", updatedAt: "2026-01-01T00:00:00Z",
  ...extra,
});

const run = (state, ...actions) => actions.reduce(threadsReducer, state);
const page = (waiting = [], recent = [], next = "", extra = {}) => (
  { type: "page", page: { waiting, recent, next }, ...extra }
);

// --- Labels ---

test("threadStateLabel returns the right text for each state", () => {
  assert.equal(threadStateLabel("asking"), "Waiting for you");
  assert.equal(threadStateLabel("working"), "Working");
  assert.equal(threadStateLabel("waiting"), "Waiting for the agent");
  assert.equal(threadStateLabel("rejected"), "Not delivered");
  assert.equal(threadStateLabel("failed"), "Failed");
  assert.equal(threadStateLabel("done"), "");
  assert.equal(threadStateLabel(""), "");
});

test("threadStateColor returns the right color class", () => {
  assert.equal(threadStateColor("asking"), "acc");
  assert.equal(threadStateColor("working"), "sky");
  assert.equal(threadStateColor("waiting"), "");
  assert.equal(threadStateColor("rejected"), "red");
  assert.equal(threadStateColor("failed"), "red");
  assert.equal(threadStateColor("done"), "ok");
  assert.equal(threadStateColor(""), "");
});

// --- State creation ---

test("createThreadsState initializes correctly", () => {
  const s = createThreadsState();
  assert.deepEqual(s.threads, []);
  assert.deepEqual(s.waiting, []);
  assert.equal(s.more, false);
  assert.equal(s.next, "");
  assert.equal(s.agent, "");
  assert.equal(s.loaded, false);
  assert.equal(s.error, "");
  assert.equal(s.selectedId, null);
});

test("createThreadsState accepts an agent filter", () => {
  const s = createThreadsState("a2");
  assert.equal(s.agent, "a2");
});

// --- Page loading ---

test("first page loads and marks loaded", () => {
  const s = run(createThreadsState(), page([], [t(3), t(2), t(1)]));
  assert.equal(s.loaded, true);
  assert.equal(s.error, "");
  assert.deepEqual(s.threads.map((x) => x.id), [3, 2, 1]);
  assert.deepEqual(s.waiting, []);
  assert.equal(s.more, false);
});

test("first page with waiting entries", () => {
  const s = run(createThreadsState(), page([t(10, { state: "asking" })], [t(3), t(2)]));
  assert.deepEqual(s.waiting.map((x) => x.id), [10]);
  assert.deepEqual(s.threads.map((x) => x.id), [3, 2]);
});

test("first page with next cursor sets more", () => {
  const s = run(createThreadsState(), page([], [t(3)], "cursor-abc"));
  assert.equal(s.more, true);
  assert.equal(s.next, "cursor-abc");
});

test("empty first page counts as loaded", () => {
  const s = run(createThreadsState(), page([], []));
  assert.equal(s.loaded, true);
  assert.deepEqual(s.threads, []);
  assert.deepEqual(s.waiting, []);
});

test("older page appends to threads", () => {
  let s = run(createThreadsState(), page([], [t(5), t(4)], "c1"));
  s = run(s, { type: "older", page: { waiting: [], recent: [t(3), t(2)], next: "c2" } });
  assert.deepEqual(s.threads.map((x) => x.id), [5, 4, 3, 2]);
  assert.equal(s.more, true);
  assert.equal(s.next, "c2");
});

test("more new threads than fit: older ones are dropped", () => {
  let s = run(createThreadsState(), page([], [t(5), t(4)], "c1"));
  // New page doesn't include 4 or 5, so there's a gap.
  s = run(s, page([], [t(10), t(9)], "c2"));
  assert.deepEqual(s.threads.map((x) => x.id), [10, 9]);
});

test("a failed refresh keeps the list", () => {
  let s = run(createThreadsState(), page([], [t(1)]));
  s = run(s, { type: "failed", error: "chat service unavailable" });
  assert.equal(s.error, "chat service unavailable");
  assert.deepEqual(s.threads.map((x) => x.id), [1]);
});

test("a good refresh after a failure clears the error", () => {
  let s = run(createThreadsState(), page([], [t(1)]));
  s = run(s, { type: "failed", error: "err" });
  s = run(s, page([], [t(1)]));
  assert.equal(s.error, "");
});

// --- Thread updates ---

test("thread action updates a thread in recent", () => {
  const s = run(createThreadsState(), page([], [t(2), t(1)]), {
    type: "thread", thread: t(1, { state: "working" }),
  });
  assert.equal(s.threads[1].state, "working");
});

test("thread action updates a thread in waiting", () => {
  const s = run(createThreadsState(), page([t(10, { state: "asking" })], []), {
    type: "thread", thread: t(10, { state: "asking", title: "updated" }),
  });
  assert.equal(s.waiting[0].title, "updated");
});

test("thread moving from waiting to recent on state change", () => {
  const s = run(createThreadsState(), page([t(10, { state: "asking" })], [t(2)]), {
    type: "thread", thread: t(10, { state: "working" }),
  });
  assert.deepEqual(s.waiting, []);
  assert.equal(s.threads.find((x) => x.id === 10)?.state, "working");
});

test("thread moving from recent to waiting on state change", () => {
  const s = run(createThreadsState(), page([], [t(10), t(2)]), {
    type: "thread", thread: t(10, { state: "asking" }),
  });
  assert.deepEqual(s.waiting.map((x) => x.id), [10]);
  assert.equal(s.threads.find((x) => x.id === 10), undefined);
});

// --- Selection ---

test("select and deselect", () => {
  let s = run(createThreadsState(), page([], [t(1)]));
  s = run(s, { type: "select", id: 1 });
  assert.equal(s.selectedId, 1);
  s = run(s, { type: "deselect" });
  assert.equal(s.selectedId, null);
});

// --- Agent filter ---

test("show with agent filter resets state", () => {
  let s = run(createThreadsState(), page([], [t(1)]));
  s = run(s, { type: "show", agent: "a2" });
  assert.equal(s.agent, "a2");
  assert.deepEqual(s.threads, []);
  assert.equal(s.loaded, false);
});

test("show without agent keeps current agent", () => {
  let s = run(createThreadsState("a1"), page([], [t(1)]));
  s = run(s, { type: "show" });
  assert.equal(s.agent, "a1");
  assert.deepEqual(s.threads, []);
});

// --- Gen/rev guards ---

test("answers for another gen are ignored", () => {
  const s = run(createThreadsState(), { type: "show", agent: "a2" });
  assert.equal(run(s, page([], [t(1)], "", { gen: 0 })), s);
  assert.equal(run(s, { type: "failed", error: "x", gen: 0 }), s);
  const updated = run(s, page([], [t(1)], "", { gen: s.gen }));
  assert.equal(updated.threads.length, 1);
});

test("answers for an old rev are ignored", () => {
  let s = run(createThreadsState(), page([], [t(1)]));
  const oldRev = s.rev - 1;
  const late = run(s, page([], [t(2), t(1)], "", { rev: oldRev }));
  assert.equal(late.threads.length, 1);
});

// --- Helpers ---

test("allThreads returns waiting first then recent", () => {
  const s = run(createThreadsState(), page([t(10, { state: "asking" })], [t(3), t(2)]));
  const ids = allThreads(s).map((x) => x.id);
  assert.deepEqual(ids, [10, 3, 2]);
});

test("findThread searches both lists", () => {
  const s = run(createThreadsState(), page([t(10, { state: "asking" })], [t(2)]));
  assert.equal(findThread(s, 10).id, 10);
  assert.equal(findThread(s, 2).id, 2);
  assert.equal(findThread(s, 99), null);
});

test("oldestRecentId returns the last thread ID", () => {
  const s = run(createThreadsState(), page([], [t(5), t(3), t(1)]));
  assert.equal(oldestRecentId(s), 1);
});

test("oldestRecentId returns 0 for empty list", () => {
  assert.equal(oldestRecentId(createThreadsState()), 0);
});

test("threadsAnnouncement announces new questions", () => {
  let s = run(createThreadsState(), page([t(1, { state: "asking" })], []));
  assert.equal(s.announcement, ""); // first page, no announcement
  s = run(s, page([t(1, { state: "asking" }), t(2, { state: "asking" })], []));
  assert.equal(s.announcement, "New question from worker");
  // Add two new ones at once
  s = run(s, page([t(1, { state: "asking" }), t(2, { state: "asking" }), t(3, { state: "asking" }), t(4, { state: "asking" })], []));
  assert.equal(s.announcement, "2 new questions");
});

test("PAGE_SIZE is exported", () => {
  assert.equal(PAGE_SIZE, 50);
});
