import test from "node:test";
import assert from "node:assert/strict";
import { helperPlaceContext, HELPER_PLACES } from "../docsLinks.js";
import { canStartNewHelperQuestion, helperQuestionPayload, helperReducer, helperStateFromError, helperStateFromQuestion, initialHelperState } from "./state.js";

test("helper state represents queue, work, answer, timeout and terminal failures", () => {
  assert.equal(helperStateFromQuestion({ status: "Queued", queuedAhead: 2 }).status, "queued");
  assert.equal(helperStateFromQuestion({ status: "Running" }, { startedAt: 1000 }, 11000).elapsedSeconds, 10);
  const answered = helperStateFromQuestion({ status: "Succeeded", answer: "done" }, { startedAt: 1000 }, 11000);
  assert.equal(answered.answer, "done");
  assert.equal(answered.elapsedSeconds, 10);
  assert.equal(helperStateFromQuestion({ status: "Failed", errorCode: "time_limit" }).status, "tooSlow");
  assert.equal(helperStateFromQuestion({ status: "Failed", errorCode: "task_failed" }).status, "failed");
  assert.equal(helperStateFromQuestion({ status: "Cancelled" }).status, "cancelled");
  assert.equal(helperStateFromQuestion({ status: "Cancelling" }).status, "cancelling");
});

test("helper refusal states retain the unsent question", () => {
  for (const [code, expected] of [["queue_full", "queueFull"], ["user_busy", "busy"], ["helper_busy", "busy"], ["helper_stopped", "helperStopped"], ["helper_unavailable", "helperUnavailable"], ["conversation_too_old", "conversationTooOld"]]) {
    const state = helperStateFromError({ body: { code } }, { ...initialHelperState(), draft: "keep me" });
    assert.equal(state.status, expected);
    assert.equal(state.draft, "keep me");
  }
});

test("network and unknown server errors keep an open question working", () => {
  const running = { ...initialHelperState(), status: "working", questionID: "q1", sent: true };
  assert.equal(helperReducer(running, { type: "error", error: new TypeError("Failed to fetch") }).status, "working");
  assert.equal(helperReducer(running, { type: "error", error: Object.assign(new Error("gateway"), { status: 503 }) }).status, "working");
});

test("network errors preserve the exact queued and cancelling state", () => {
  const queued = helperReducer(initialHelperState(), { type: "accepted", now: 1, question: { id: "q", status: "Queued", queuedAhead: 1 } });
  assert.equal(helperReducer(queued, { type: "error", error: new TypeError("Failed to fetch") }), queued);
  const cancelling = helperReducer(queued, { type: "cancelling" });
  assert.equal(helperReducer(cancelling, { type: "error", error: new TypeError("Failed to fetch") }), cancelling);
});

test("cancel racing with a finished question keeps the current state", () => {
  const queued = helperReducer(initialHelperState(), { type: "accepted", now: 1, question: { id: "q", status: "Queued", queuedAhead: 1 } });
  const error = { status: 409, body: { code: "question_closed" } };
  assert.equal(helperReducer(queued, { type: "error", error }), queued);
});

test("place context only sends allowlisted fields and applies directional clipping", () => {
  const dockerfile = "D".repeat(9000);
  const error = "E".repeat(3000);
  const fields = helperPlaceContext("images/failed-build", { dockerfile, error, password: "never" });
  assert.deepEqual(fields.map(({ label }) => label), ["Recipe name", "Dockerfile (current recipe)", "Build error"]);
  assert.equal(fields[1].value, dockerfile.slice(0, 6000));
  assert.equal(fields[1].truncated, true);
  assert.equal(fields[2].value, error.slice(-1800));
  assert.equal(fields[2].truncated, true);
  assert.ok(fields.reduce((n, field) => n + field.label.length + field.value.length, 0) <= 8192);
  assert.throws(() => helperPlaceContext("other", {}), /Unknown helper place/);
});

test("recipe context omits Dockerfile on request and payload strips local clipping flags", () => {
  const place = HELPER_PLACES["images/recipe-editor"];
  const fields = helperPlaceContext("images/recipe-editor", { recipeName: "custom", dockerfile: "FROM alpine" }, false);
  assert.deepEqual(fields.map((field) => field.label), ["Recipe name"]);
  assert.deepEqual(helperQuestionPayload("images/recipe-editor", place, "help", fields), {
    place: "images/recipe-editor", docsPage: "/docs/admin/images/", fields: [{ label: "Recipe name", value: "custom" }], question: "help",
  });
  assert.deepEqual(helperQuestionPayload("images/recipe-editor", place, "help", [{ label: "Recipe name", value: "" }, { label: "Dockerfile", value: "FROM alpine" }]).fields, [{ label: "Dockerfile", value: "FROM alpine" }]);
});

test("capability documentation path is an optional helper request field", () => {
  const place = HELPER_PLACES["harness/capability"];
  const payload = helperQuestionPayload("harness/capability", place, "help", [], "", "/docs/use/capabilities/browser/");
  assert.equal(payload.capabilityDocs, "/docs/use/capabilities/browser/");
  assert.equal("capabilityDocs" in helperQuestionPayload("harness/capability", place, "help", []), false);
});

test("context truncation counts UTF-8 bytes and keeps directional ends", () => {
  const fields = helperPlaceContext("images/failed-build", { dockerfile: "😀".repeat(3000), error: "é".repeat(2000) });
  assert.ok(new TextEncoder().encode(fields[1].value).length <= 6000);
  assert.ok(new TextEncoder().encode(fields[2].value).length <= 1800);
  assert.equal(fields[1].value, "😀".repeat(1500));
  assert.equal(fields[2].value, "é".repeat(900));
});

test("new question clears the prior answer while preserving the new draft", () => {
  const state = { ...initialHelperState(), status: "answered", answer: "old", draft: "follow up" };
  const next = helperReducer(state, { type: "new" });
  assert.equal(next.status, "nothingAsked");
  assert.equal(next.answer, "");
  assert.equal(next.draft, "follow up");
  assert.deepEqual(next.turns, []);
});

test("accepted questions create ordered persisted conversation turns", () => {
  let state = helperReducer(initialHelperState(), { type: "draft", value: "first" });
  state = helperReducer(state, { type: "asking", question: "first", now: 100 });
  state = helperReducer(state, { type: "accepted", now: 100, question: { id: "q1", status: "Running" } });
  state = helperReducer(state, { type: "question", now: 500, question: { id: "q1", status: "Succeeded", answer: "one" } });
  assert.deepEqual(state.turns, [{ question: "first", answer: "one", elapsedSeconds: 0, id: "q1" }]);
  state = helperReducer(state, { type: "draft", value: "second" });
  state = helperReducer(state, { type: "asking", question: "second", now: 600 });
  state = helperReducer(state, { type: "accepted", now: 600, question: { id: "q2", status: "Running" } });
  assert.deepEqual(state.turns.map((turn) => turn.question), ["first", "second"]);
});

test("asking the same question again adds a separate turn", () => {
  const events = [
    { type: "asking", question: "Q1" },
    { type: "accepted", now: 0, question: { id: "a", status: "Queued", queuedAhead: 1 } },
    { type: "question", now: 9, question: { id: "a", status: "Succeeded", answer: "A1" } },
    { type: "asking", question: "Q1" },
    { type: "accepted", now: 10, question: { id: "b", status: "Queued", queuedAhead: 0 } },
  ];
  const state = events.reduce(helperReducer, initialHelperState());
  assert.deepEqual(state.turns.map((turn) => [turn.question, turn.answer]), [["Q1", "A1"], ["Q1", ""]]);
});

test("queue time is not counted as answer time", () => {
  let state = helperReducer(initialHelperState(), { type: "asking", question: "help", now: 0 });
  state = helperReducer(state, { type: "accepted", now: 0, question: { id: "q", status: "Queued", queuedAhead: 1 } });
  state = helperReducer(state, { type: "question", now: 40000, question: { id: "q", status: "Running" } });
  state = helperReducer(state, { type: "question", now: 47000, question: { id: "q", status: "Succeeded", answer: "done" } });
  assert.equal(state.elapsedSeconds, 7);
  assert.equal(state.turns[0].elapsedSeconds, 7);
});

test("working seconds update the latest persisted turn", () => {
  const state = { ...initialHelperState(), status: "working", startedAt: 100, turns: [{ question: "help", answer: "", elapsedSeconds: 0 }] };
  assert.equal(helperReducer(state, { type: "elapsed", seconds: 12 }).turns[0].elapsedSeconds, 12);
});

test("sending is separate from working and cannot accumulate elapsed time", () => {
  const state = helperReducer(initialHelperState(), { type: "asking", question: "Q1" });
  assert.equal(state.status, "sending");
  assert.equal(state.startedAt, 0);
  assert.equal(helperReducer(state, { type: "elapsed", seconds: 20 }), state);
});

test("new question is unavailable while a helper question is open", () => {
  for (const status of ["sending", "queued", "working", "cancelling"]) assert.equal(canStartNewHelperQuestion({ status, turns: [{ question: "Q1" }] }), false);
  assert.equal(canStartNewHelperQuestion({ status: "answered", turns: [{ question: "Q1" }] }), true);
});

test("available helper resumes saved conversation after stopped or unavailable state", () => {
  const previous = { ...initialHelperState(), status: "answered", turns: [{ question: "Q1", answer: "A1", elapsedSeconds: 4 }] };
  for (const code of ["helper_stopped", "helper_unavailable"]) {
    const blocked = helperReducer(previous, { type: "error", error: { body: { code } } });
    assert.equal(helperReducer(blocked, { type: "available" }).status, "answered");
  }
  const empty = helperReducer(helperReducer(initialHelperState(), { type: "error", error: { body: { code: "helper_stopped" } } }), { type: "available" });
  assert.equal(empty.status, "nothingAsked");
  const sending = helperReducer(helperReducer(initialHelperState(), { type: "asking", question: "Q1" }), { type: "error", error: { body: { code: "helper_unavailable" } } });
  assert.equal(helperReducer(sending, { type: "available" }).status, "nothingAsked");
});
