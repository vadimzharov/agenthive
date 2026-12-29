import test from "node:test";
import assert from "node:assert/strict";
import { botState, buttonLabel, dialogStep, formatSeconds, secondsLeft, telegramChannel } from "./chatTelegram.js";

const entry = (x = {}) => ({ channel: "telegram", configured: true, linked: false, blocked: false, ...x });
const now = Date.parse("2026-12-29T10:00:00Z");
const code = { code: "ABCD", expiresAt: "2026-12-29T10:10:00Z" };

test("the channel comes from the response's list, only with a bot", () => {
  assert.equal(telegramChannel({ channels: [entry()] }).channel, "telegram");
  assert.equal(telegramChannel({ channels: [entry({ configured: false })] }), null);
  for (const none of [{ channels: [] }, { channels: null }, {}, null, undefined]) assert.equal(telegramChannel(none), null);
});

test("the button says who is connected", () => {
  assert.equal(buttonLabel(entry()), "Connect Telegram");
  assert.equal(buttonLabel(entry({ linked: true, displayName: "@alice" })), "Telegram: @alice");
  assert.equal(buttonLabel(entry({ linked: true, blocked: true, displayName: "@alice" })), "Telegram: blocked");
});

test("the dialog's steps", () => {
  assert.equal(dialogStep(entry(), null, now), "start");
  assert.equal(dialogStep(entry(), code, now), "code");
  assert.equal(dialogStep(entry(), code, now + 600_000), "expired");
  assert.equal(dialogStep(entry({ linked: true }), code, now), "linked");
  assert.equal(dialogStep(entry({ linked: true, blocked: true }), null, now), "blocked");
});

test("time left never goes below zero, a missing date is over", () => {
  assert.equal(secondsLeft(code, now), 600);
  assert.equal(secondsLeft(code, now + 599_500), 0);
  assert.equal(secondsLeft(code, now + 900_000), 0);
  assert.equal(secondsLeft({}, now), 0);
  assert.equal(secondsLeft(null, now), 0);
  assert.equal(formatSeconds(600), "10:00");
  assert.equal(formatSeconds(65), "1:05");
});

test("unknown bot states count as off", () => {
  assert.deepEqual(botState("connected"), { label: "Connected", tone: "ok" });
  assert.deepEqual(botState("error"), { label: "Error", tone: "warn" });
  assert.deepEqual(botState("new"), { label: "Off", tone: "off" });
});
