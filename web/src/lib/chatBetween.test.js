import test from "node:test";
import assert from "node:assert/strict";
import {
  threadTitle, threadTeam, isBetweenAgents, workingAgent, ownerCanWrite,
  betweenDeliveryText, deliveryTone, messagesWithoutYouText, isClosed,
  betweenHeaderTitle, betweenHeaderSubtitle,
  chatEntryAuthor, otherPeer, deliveryItemForReply, betweenControls, closedText, pausedBar,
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

test("deliveryItemForReply finds the question a reply answered", () => {
  const to = { agentId: "a2" };
  const first = { kind: "message", run: { id: "run-1" }, question: { id: 7, to, answer: { text: "Use INFO" } } };
  const back = { kind: "message", run: { id: "run-2" }, question: { id: 8, to: { agentId: "a1" }, answer: { text: "Production" } } };
  // a2 asked back, so it answers the first question in a third run
  assert.equal(deliveryItemForReply([first, back], { agentId: "a2", text: "Use INFO", run: { id: "run-3" } }), first);
  assert.equal(deliveryItemForReply([first, back], { agentId: "a1", text: "Production", run: { id: "run-2" } }), back);
  assert.equal(deliveryItemForReply([first], { agentId: "a2", text: "Use INFO, and", run: { id: "run-1" } }), first);
  assert.equal(deliveryItemForReply([], { agentId: "a2" }), null);
  // The agent left the team while it worked: its late reply went nowhere.
  const failed = { ...first, question: { ...first.question, answer: { text: "claude-1 left the team payments.", failed: true } } };
  assert.equal(deliveryItemForReply([failed], { agentId: "a2", text: "Use INFO", run: { id: "run-1" } }), null);
});

test("closedText is written for the owner", () => {
  assert.equal(closedText({ closedReason: "Your owner stopped this conversation." }), "Closed. You stopped this conversation.");
  assert.equal(closedText({ closedReason: "claude-1 left the team payments." }), "Closed. claude-1 left the team payments.");
  assert.equal(closedText({}), "Closed.");
});

test("betweenDeliveryText", () => {
  const text = (question) => betweenDeliveryText({ question }, "codex-2");
  assert.equal(text({ delivery: "delivered", origin: { sessionId: "s1" } }), "Delivered to the terminal of codex-2");
  assert.equal(text({ delivery: "delivered", origin: { conversationId: 4 } }), "Delivered to codex-2");
  assert.equal(text({ delivery: "pending" }), "Not delivered yet");
  assert.equal(text({ delivery: "failed", detail: "agent stopped" }), "Couldn't be delivered: agent stopped");
  assert.equal(text({ delivery: "none" }), "");
  assert.equal(betweenDeliveryText(null), "");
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
  assert.equal(messagesWithoutYouText(between({ messages: 21, paused: true })), "20 of 20 messages without you");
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
  assert.equal(betweenHeaderSubtitle(between()), "Team payments · 6 of 20 messages without you");
  assert.equal(betweenHeaderSubtitle(between({ paused: true })), "Team payments · paused");
  assert.equal(betweenHeaderSubtitle(between({ paused: true, closedAt: "now" })), "Team payments · closed");
  assert.equal(betweenHeaderSubtitle(undefined), "");
});

test("buttons and pause bar follow the two agents, not the conversation's state", () => {
  const cases = [
    [{ state: "working", between: between() }, ["pause", "stop"], undefined],
    [{ state: "done", between: between({ paused: true, pausedByOwner: true }) }, ["continue", "stop"], "You paused codex-2 and claude-1"],
    [{ state: "paused", between: between({ paused: true, messages: 21 }) }, ["continue", "stop"], "Paused: codex-2 and claude-1 sent 20 messages without you"],
    [{ state: "closed", between: between({ paused: true, closedAt: "now" }) }, [], undefined],
  ];
  for (const [conversation, controls, title] of cases) {
    assert.deepEqual(betweenControls(conversation), controls);
    assert.equal(pausedBar(conversation.between)?.title, title);
  }
  assert.deepEqual(betweenControls({ state: "asking" }), []);
  assert.equal(pausedBar(undefined), null);
});
