import test from "node:test";
import assert from "node:assert/strict";
import {
  threadTitle, threadTeam, isBetweenAgents, workingAgent, ownerCanWrite,
  betweenDeliveryText, deliveryTone, messagesWithoutYouText, isClosed,
  betweenHeaderTitle, betweenHeaderSubtitle,
  chatEntryAuthor, otherPeer, deliveryItemForReply, betweenControls, betweenStatusText,
} from "./chatBetween.js";

const peer = (id, name, role) => ({ agentId: id, agentName: name, role });
const between = (overrides = {}) => ({
  teamId: "t1", teamName: "payments",
  from: peer("a1", "codex-2", "developer"),
  to: peer("a2", "claude-1", "architect"),
  messages: 6, limit: 20, paused: false, ...overrides,
});

test("threadTitle returns both names for between-agent", () => {
  const b = between();
  assert.equal(threadTitle({ between: b }), "codex-2 and claude-1");
});

test("threadTitle returns agentName for regular conversation", () => {
  assert.equal(threadTitle({ agentName: "worker", between: undefined }), "worker");
});

test("threadTeam returns team name", () => {
  assert.equal(threadTeam({ between: between() }), "payments");
  assert.equal(threadTeam({ between: undefined }), "");
});

test("isBetweenAgents", () => {
  assert.equal(isBetweenAgents({ between: between() }), true);
  assert.equal(isBetweenAgents({ between: undefined }), false);
  assert.equal(isBetweenAgents(null), false);
});

test("workingAgent returns to peer", () => {
  const b = between();
  const w = workingAgent({ between: b, agentId: b.to.agentId });
  assert.equal(w.agentName, "claude-1");
  assert.equal(w.role, "architect");
});

test("ownerCanWrite", () => {
  assert.equal(ownerCanWrite({ between: between(), state: "asking" }), true);
  assert.equal(ownerCanWrite({ between: between(), state: "asking-agent" }), false);
  assert.equal(ownerCanWrite({ between: between(), state: "working" }), false);
  assert.equal(ownerCanWrite({ between: between(), state: "paused" }), false);
  assert.equal(ownerCanWrite({ state: "asking" }), false);
});

test("chatEntryAuthor preserves owner names and styling, and identifies between-agent authors", () => {
  assert.deepEqual(chatEntryAuthor({ kind: "message", by: "local:kim" }, "local:kim"), { name: "You", me: true, role: "" });
  assert.deepEqual(chatEntryAuthor({ kind: "message", by: "local:sam" }, "local:kim"), { name: "sam", me: false, role: "" });
  assert.deepEqual(chatEntryAuthor({ kind: "reply" }, "local:kim", undefined, "worker"), { name: "worker", me: false, role: "" });
  assert.deepEqual(chatEntryAuthor({ kind: "question", agentId: "a1" }, "local:kim", undefined, "worker"), { name: "worker", me: false, role: "" });
  assert.deepEqual(chatEntryAuthor({ kind: "failure" }, "local:kim", undefined, "worker"), { name: "worker", me: false, role: "" });
  const b = between();
  assert.deepEqual(chatEntryAuthor({ agentId: "a1", by: "ignored" }, "local:kim", b), { name: "codex-2", me: false, role: "developer" });
  assert.equal(otherPeer(b, "a1").agentName, "claude-1");
  assert.equal(otherPeer(b, "missing"), b.from);
});

test("deliveryItemForReply reads delivery from the message that started the run", () => {
  const message = { kind: "message", run: { id: "run-1" }, question: { id: 7, delivery: "failed" } };
  assert.equal(deliveryItemForReply([message], { kind: "reply", run: { id: "run-1" } }), message);
  assert.equal(deliveryItemForReply([], { kind: "reply" }), null);
});

test("betweenDeliveryText", () => {
  assert.equal(betweenDeliveryText({ question: { delivery: "delivered", detail: "terminal of codex-2" } }), "Delivered to the terminal of codex-2");
  assert.equal(betweenDeliveryText({ question: { delivery: "pending" } }), "Not delivered yet");
  assert.equal(betweenDeliveryText({ question: { delivery: "failed", detail: "agent stopped" } }), "Couldn't be delivered: agent stopped");
  assert.equal(betweenDeliveryText({ question: { delivery: "none" } }), "");
  assert.equal(betweenDeliveryText({}), "");
});

test("deliveryTone", () => {
  assert.equal(deliveryTone({ question: { delivery: "delivered" } }), "success");
  assert.equal(deliveryTone({ question: { delivery: "failed" } }), "danger");
  assert.equal(deliveryTone({ question: { delivery: "pending" } }), "accent");
  assert.equal(deliveryTone({ question: { delivery: "none" } }), "");
  assert.equal(deliveryTone({}), "");
});

test("messagesWithoutYouText", () => {
  assert.equal(messagesWithoutYouText(between()), "6 of 20 messages without you");
  assert.equal(messagesWithoutYouText(between({ paused: true })), "6 of 20 messages without you");
  assert.equal(messagesWithoutYouText(undefined), "");
});

test("isClosed", () => {
  assert.equal(isClosed({ between: between({ closedAt: "2026-01-01T00:00:00Z" }) }), true);
  assert.equal(isClosed({ between: between() }), false);
  assert.equal(isClosed({}), false);
});

test("betweenHeaderTitle", () => {
  assert.equal(betweenHeaderTitle(between()), "codex-2 and claude-1");
  assert.equal(betweenHeaderTitle(undefined), "");
});

test("betweenHeaderSubtitle", () => {
  assert.equal(betweenHeaderSubtitle(between()), "payments · 6 of 20 messages without you");
  assert.equal(betweenHeaderSubtitle(between({ paused: true })), "payments · 6 of 20 messages without you · paused");
  assert.equal(betweenHeaderSubtitle(between({ closedAt: "now" })), "payments · 6 of 20 messages without you · closed");
  assert.equal(betweenHeaderSubtitle(undefined), "");
});

test("between state table: active, paused by owner, paused by limit, closed", () => {
  const cases = [
    [{ state: "working", between: between() }, ["pause", "stop"], ""],
    [{ state: "paused", between: between() }, ["pause", "stop"], ""],
    [{ state: "paused", between: between({ paused: true, pausedByOwner: true }) }, ["continue", "stop"], "You paused this conversation."],
    [{ state: "waiting", between: between({ paused: true }) }, ["continue", "stop"], "message limit"],
    [{ state: "done", between: between({ closedAt: "now", closedReason: "left team" }) }, [], "Closed. left team"],
  ];
  for (const [conversation, controls, bar] of cases) {
    assert.deepEqual(betweenControls(conversation), controls);
    assert.equal(betweenStatusText(conversation).includes(bar), true);
  }
  assert.deepEqual(betweenControls({ state: "asking" }), []);
  assert.equal(betweenStatusText({ state: "asking" }), "");
});
