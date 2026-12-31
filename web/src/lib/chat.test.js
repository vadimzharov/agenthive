import test from "node:test";
import assert from "node:assert/strict";
import { channelLabel, chatLimits, chatLimitsForm, chatLimitsPayload, deliveryLabel, openQuestionsByAgent, telegramOffer, validHistoryDays } from "./chat.js";

const q = (id, extra = {}) => ({ id, agentId: "a1", agentName: "worker", text: `question ${id}`, status: "open", ...extra });
const answered = (id, text = "yes") => q(id, { status: "answered", answer: { text, by: "local:kim", channel: "telegram" } });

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

test("without a Telegram bot, admins can set it up and others are told whom to ask", () => {
  const channel = { channel: "telegram", configured: true, linked: false };
  assert.equal(telegramOffer({ channel, loaded: true, isAdmin: false }), "account");
  assert.equal(telegramOffer({ channel: null, loaded: true, isAdmin: true }), "setup");
  assert.equal(telegramOffer({ channel: null, loaded: true, isAdmin: false }), "ask-admin");
  assert.equal(telegramOffer({ channel: null, loaded: false, isAdmin: true }), "");
});

test("open questions are counted per agent", () => {
  const counts = openQuestionsByAgent([q(1), q(2), q(3, { agentId: "a2" }), q(5, { to: { agentId: "a3" } }), answered(4)]);
  assert.deepEqual([...counts], [["a1", 2], ["a2", 1]]);
  assert.equal(openQuestionsByAgent(undefined).size, 0);
});

test("history days: a whole number from 1 to 3650", () => {
  for (const ok of ["1", "90", "3650"]) assert.equal(validHistoryDays(ok), true, ok);
  for (const bad of ["", "0", "3651", "1.5", "-1", "1e3"]) assert.equal(validHistoryDays(bad), false, bad);
});

test("limits: only the one for the install can be empty, which means none", () => {
  const settings = { historyDays: 90, maxRunsPerUser: 5, maxRuns: 0, messagesPerHour: 60, runMinutes: 60 };
  const form = chatLimitsForm(settings);
  assert.deepEqual(form, { maxRunsPerUser: "5", maxRuns: "", messagesPerHour: "60", runMinutes: "60" });
  assert.deepEqual(chatLimitsPayload(form), { maxRunsPerUser: 5, maxRuns: 0, messagesPerHour: 60, runMinutes: 60 });
  for (const [field, limit] of Object.entries(chatLimits)) {
    assert.equal(limit.error(form[field]), "", field);
    assert.equal(limit.error("") === "", field === "maxRuns", field);
    for (const bad of ["0", "-1", "1.5", "x"]) assert.notEqual(limit.error(bad), "", `${field} ${bad}`);
  }
  assert.equal(chatLimits.runMinutes.error("1440"), "");
  assert.notEqual(chatLimits.runMinutes.error("1441"), "");
});
