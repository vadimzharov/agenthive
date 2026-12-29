import { test } from "node:test";
import assert from "node:assert/strict";
import {
  statusLabel,
  kindLabel,
  deliveryLabel,
  questionState,
  sortOldestFirst,
  sortNewestFirst,
  mergeRefresh,
  countOpen,
  channelLabel,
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

// --- mergeRefresh ---

test("mergeRefresh: new questions appended", () => {
  const existing = [{ id: 1 }];
  const fresh = [{ id: 2 }];
  const merged = mergeRefresh(existing, fresh);
  assert.deepEqual(merged.map((q) => q.id), [1, 2]);
});

test("mergeRefresh: updated questions replaced", () => {
  const existing = [{ id: 1, status: "open" }];
  const fresh = [{ id: 1, status: "answered" }];
  const merged = mergeRefresh(existing, fresh);
  assert.equal(merged[0].status, "answered");
});

test("mergeRefresh: empty existing", () => {
  const merged = mergeRefresh([], [{ id: 1 }]);
  assert.deepEqual(merged.map((q) => q.id), [1]);
});

test("mergeRefresh: empty fresh", () => {
  const merged = mergeRefresh([{ id: 1 }], []);
  assert.deepEqual(merged.map((q) => q.id), [1]);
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
