import test from "node:test";
import assert from "node:assert/strict";
import {
  answerDraft, chatAgents, conversationComposer, conversationReducer, createConversationState, duration, initials, lastEntryOfRun, messageDraft, messageStateText,
  oldestItemId, questionComposer, setDraft, unsentAnswers, withActiveRun,
} from "./chatConversation.js";

const msg = (id, extra = {}) => ({ id, kind: "message", text: `m${id}`, state: "done", ...extra });
const ask = (id, questionId, status = "open") => ({ id, kind: "question", question: { id: questionId, kind: "question", status, origin: { taskId: "t" } } });
const detail = (items, more = false, extra = {}) => ({ id: 5, agentName: "worker", state: "done", ...extra, items, more });
const page = (...args) => ({ type: "page", detail: detail(...args) });
const run = (state, ...actions) => actions.reduce(conversationReducer, state);
const loaded = (...args) => run(createConversationState(), page(...args));
const ids = (s) => s.items.map((i) => i.id);
const ready = { exists: true, hasChat: true, stopped: false };

test("a refresh updates the entries that are already there", () => {
  const s = run(loaded([msg(1, { state: "running" })], false, { state: "working" }), page([msg(1), { id: 2, kind: "reply", text: "ok" }]));
  assert.deepEqual([ids(s), s.items[0].state, s.conversation.state], [[1, 2], "done", "done"]);
  assert.equal(s.conversation.items, undefined);
});

test("older entries stay after a refresh, and the next page starts before them", () => {
  let s = run(loaded([msg(8), msg(9)], true), { type: "older", before: 8, detail: detail([msg(6), msg(7)], true) });
  assert.equal(oldestItemId(s), 6);
  s = run(s, page([msg(9), msg(10)], true));
  assert.deepEqual([ids(s), s.more], [[6, 7, 8, 9, 10], true]);
  assert.equal(run(s, { type: "older", before: 8, detail: detail([msg(6), msg(7)]) }), s, "the same page twice");
});

test("more new entries than fit on a page: start over", () => {
  const s = run(loaded([msg(1), msg(2)]), page([msg(8), msg(9)], true));
  assert.deepEqual([ids(s), s.more], [[8, 9], true]);
});

test("what the user did shows at once, and an older refresh can't undo it", () => {
  const before = loaded([msg(1)]);
  let s = run(before, { type: "item", item: msg(2, { state: "waiting" }) });
  assert.equal(run(s, { ...page([msg(1)]), rev: before.rev }), s);
  s = run(s, { type: "item", item: msg(2, { state: "cancelled" }) });
  assert.deepEqual([ids(s), s.items[1].state], [[1, 2], "cancelled"]);
});

test("answers for another conversation are ignored", () => {
  const before = loaded([msg(1)]);
  const s = run(before, { type: "open" });
  assert.deepEqual([s.loaded, s.items], [false, []]);
  assert.equal(run(s, { ...page([msg(1)]), gen: before.gen }), s);
});

test("a failed refresh keeps the entries", () => {
  const s = run(loaded([msg(1)]), { type: "failed", error: "offline" });
  assert.deepEqual([ids(s), s.error], [[1], "offline"]);
  assert.equal(run(s, page([msg(1)])).error, "");
});

test("the text under a message", () => {
  assert.equal(messageStateText(msg(1, { state: "waiting", ahead: 1 })), "Waiting. The agent gets to 1 other message first.");
  assert.equal(messageStateText(msg(1, { state: "waiting", ahead: 2, detail: "The agent is restarting." })), "Waiting. The agent is restarting.");
  assert.equal(messageStateText(msg(1, { state: "waiting" })), "Waiting for the agent");
  assert.equal(messageStateText(msg(1, { state: "rejected", detail: "the agent is stopped" })), "Not delivered: the agent is stopped");
  assert.equal(messageStateText(msg(1)), "");
});

test("the oldest open question is answered first, then messages are possible again", () => {
  const s = loaded([msg(1), ask(2, 40, "answered"), ask(3, 41), ask(4, 42)], false, { state: "asking" });
  const c = conversationComposer(s, ready);
  assert.deepEqual([c.mode, c.question.id, c.draftKey], ["answer", 41, answerDraft(41)]);
  assert.equal(conversationComposer(s, { ...ready, stopped: true }).mode, "answer", "an answer waits for a stopped agent");
  const done = conversationComposer(loaded([msg(1), ask(2, 40, "answered")]), ready);
  assert.deepEqual([done.mode, done.draftKey, done.placeholder], ["message", messageDraft(5), "Write to worker"]);
});

test("an open question that isn't loaded blocks a new message", () => {
  assert.equal(conversationComposer(loaded([msg(9)], true, { state: "asking" }), ready).mode, "disabled");
});

test("writing depends on the agent now, not on how the last message ended", () => {
  const s = loaded([msg(1, { state: "rejected" })], false, { state: "rejected" });
  assert.equal(conversationComposer(s, ready).mode, "message");
  assert.equal(conversationComposer(s, { ...ready, stopped: true }).placeholder, "Start the agent to write to it.");
  assert.equal(conversationComposer(s, { ...ready, hasChat: false }).placeholder, "Add Chat to the agent to write to it.");
  assert.equal(conversationComposer(s, { exists: false }).placeholder, "This agent was deleted.");
  assert.match(conversationComposer(loaded([msg(1)], false, { state: "working" }), ready).placeholder, /after this run/);
  assert.equal(conversationComposer(createConversationState(), ready).mode, "none");
});

test("terminal and task questions can only be answered while they're open, notes never", () => {
  const q = { id: 42, kind: "question", status: "open", origin: { sessionId: "s" } };
  assert.deepEqual([questionComposer(q).mode, questionComposer(q).draftKey], ["answer", answerDraft(42)]);
  assert.match(questionComposer(q).placeholder, /terminal session/);
  assert.match(questionComposer({ ...q, origin: { taskId: "t" } }).placeholder, /task/);
  assert.equal(questionComposer({ ...q, status: "answered" }).title, "This session continues in the terminal");
  assert.equal(questionComposer({ ...q, kind: "note", status: "note" }).title, "You can't reply to a note");
});

test("typed text is kept per question and per conversation", () => {
  let drafts = setDraft(setDraft({}, answerDraft(5), "yes"), messageDraft(5), "next");
  assert.deepEqual([drafts[answerDraft(5)], drafts[messageDraft(5)]], ["yes", "next"]);
  assert.deepEqual(unsentAnswers([ask(1, 5)], drafts), []);
  assert.equal(unsentAnswers([ask(1, 5, "answered")], drafts)[0].text, "yes", "somebody else answered first");
  drafts = setDraft(drafts, answerDraft(5), "");
  assert.deepEqual(drafts, { [messageDraft(5)]: "next" });
});

test("the active run goes above the messages that still wait", () => {
  const items = [msg(1), msg(2, { state: "waiting" }), msg(3, { state: "waiting" })];
  assert.deepEqual(withActiveRun(items, { id: "r" }).map((i) => i.id), [1, "run", 2, 3]);
  assert.deepEqual(withActiveRun([msg(1)], { id: "r" }, true)[1], { id: "run", kind: "working", run: { id: "r" }, asking: true });
  assert.equal(withActiveRun(items, undefined), items);
});

test("a run's duration and output belong to its last entry, once it ended", () => {
  const ended = { id: "a", startedAt: "2026-01-01T10:00:00Z", endedAt: "2026-01-01T10:01:00Z" };
  const items = [msg(1, { run: ended }), { id: 2, kind: "note", run: ended }, { id: 3, kind: "reply", run: ended }, { id: 4, kind: "question", run: { id: "b" } }];
  assert.deepEqual([...lastEntryOfRun(items)], [3]);
});

test("durations are short", () => {
  const at = (s) => new Date(Date.UTC(2026, 0, 1) + s * 1000).toISOString();
  for (const [s, text] of [[0, "0s"], [48, "48s"], [400, "6m 40s"], [3900, "1h 5m"], [-5, "0s"]]) assert.equal(duration(at(0), at(s)), text);
  assert.equal(initials("codex-2"), "Co");
});

test("only the user's own persistent agents, and those of old entries", () => {
  const inst = (id, spec, extra) => ({ spec: { id, name: id, mode: "persistent", owner: "local:kim", ...spec }, ...extra });
  const list = [
    inst("b", { capabilities: { chat: {} } }, { activeTask: { status: "Running" } }),
    inst("a", { stopped: true }), inst("task", { mode: "task" }), inst("other", { owner: "local:sam" }),
  ];
  const agents = chatAgents(list, [{ agentId: "gone", agentName: "gone" }], { subject: "local:kim" }, "local");
  assert.deepEqual(agents.map((a) => a.id), ["a", "b", "gone"]);
  assert.deepEqual(agents[1], { id: "b", name: "b", exists: true, stopped: false, hasChat: true, busy: true });
  assert.equal(agents[0].stopped, true);
  assert.equal(agents[2].exists, false);
});

// Between-agent conversations (#1336 part E)
const between = { from: { agentId: "a1", agentName: "dev", role: "developer" }, to: { agentId: "a2", agentName: "arch", role: "architect" }, teamId: "t1", teamName: "payments", messages: 5, limit: 20, paused: false };

test("conversationComposer: between-agent with no open question to owner", () => {
  const s = loaded([msg(1)], false, { state: "working", between });
  const c = conversationComposer(s, ready);
  assert.equal(c.mode, "none");
  assert.match(c.title, /read this conversation/);
});

test("conversationComposer: between-agent with asking state and open question to owner", () => {
  const s = loaded([msg(1), ask(2, 42)], false, { state: "asking", between });
  const c = conversationComposer(s, ready);
  assert.equal(c.mode, "answer");
  assert.equal(c.question.id, 42);
});

test("conversationComposer ignores open questions addressed to a teammate", () => {
  const s = loaded([msg(1), { ...ask(2, 42), question: { ...ask(2, 42).question, to: { agentId: "a2" } } }], false, { state: "asking-agent", between });
  assert.equal(conversationComposer(s, ready).mode, "none");
  // The open question to the owner is further up.
  const more = loaded([msg(1)], true, { state: "asking", between });
  assert.match(conversationComposer(more, ready).placeholder, /Load the older entries/);
});

test("conversationComposer: owner conversation ignores open teammate questions and stays writable", () => {
  const s = loaded([{ ...ask(1, 42), question: { ...ask(1, 42).question, to: { agentId: "a2" } } }], false, { state: "asking-agent" });
  const c = conversationComposer(s, ready);
  assert.equal(c.mode, "message");
  assert.equal(c.placeholder, "You can write now. The agent gets it after this work.");
});

test("conversationComposer: between-agent paused has no text field", () => {
  const s = loaded([msg(1)], false, { state: "paused", between });
  const c = conversationComposer(s, ready);
  assert.equal(c.mode, "none");
});

test("conversationComposer: between-agent closed has no text field", () => {
  const s = loaded([msg(1)], false, { state: "done", between: { ...between, closedAt: "2026-01-01" } });
  const c = conversationComposer(s, ready);
  assert.deepEqual([c.mode, c.title], ["none", ""]); // the bar says why
});
