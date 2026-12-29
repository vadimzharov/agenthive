import test from "node:test";
import assert from "node:assert/strict";
import {
	linkState, isConfigured, linkedDisplayName,
	codeTimeLeft, isCodeValid, formatCodeTime,
	telegramStateLabel, shouldPollState, telegramStateTone,
	CODE_EXPIRY_MS, CODE_POLL_MS, TELEGRAM_STATE_POLL_MS, TELEGRAM_STATE_POLL_MAX_MS,
} from "./chatTelegram.js";

test("constants", () => {
	assert.equal(CODE_EXPIRY_MS, 10 * 60 * 1000);
	assert.equal(CODE_POLL_MS, 3000);
	assert.equal(TELEGRAM_STATE_POLL_MS, 3000);
	assert.equal(TELEGRAM_STATE_POLL_MAX_MS, 60 * 1000);
});

test("linkState: none when no telegram channel", () => {
	assert.equal(linkState([]), "none");
	assert.equal(linkState(), "none");
	assert.equal(linkState(null), "none");
});

test("linkState: none when not linked", () => {
	assert.equal(linkState([{ channel: "telegram", configured: true, linked: false }]), "none");
});

test("linkState: linked", () => {
	assert.equal(linkState([{ channel: "telegram", configured: true, linked: true }]), "linked");
	assert.equal(linkState([
		{ channel: "telegram", configured: true, linked: true, displayName: "@alice" },
	]), "linked");
});

test("linkState: blocked", () => {
	assert.equal(linkState([{ channel: "telegram", configured: true, linked: true, blocked: true }]), "blocked");
});

test("isConfigured", () => {
	assert.equal(isConfigured([]), false);
	assert.equal(isConfigured(null), false);
	assert.equal(isConfigured([{ channel: "telegram", configured: true }]), true);
	assert.equal(isConfigured([{ channel: "telegram", configured: false }]), false);
	assert.equal(isConfigured([{ channel: "slack", configured: true }]), false);
});

test("linkedDisplayName", () => {
	assert.equal(linkedDisplayName([]), "");
	assert.equal(linkedDisplayName(null), "");
	assert.equal(linkedDisplayName([{ channel: "telegram", linked: false }]), "");
	assert.equal(linkedDisplayName([{ channel: "telegram", linked: true, displayName: "@bob" }]), "@bob");
});

test("codeTimeLeft and isCodeValid", () => {
	// Future expiry
	const future = new Date(Date.now() + 300_000).toISOString();
	assert.ok(codeTimeLeft(future) >= 299, "should be ~300s");
	assert.ok(codeTimeLeft(future) <= 300, "should be <= 300s");
	assert.equal(isCodeValid(future), true);

	// Past expiry
	const past = new Date(Date.now() - 10_000).toISOString();
	assert.equal(codeTimeLeft(past), 0);
	assert.equal(isCodeValid(past), false);

	// No expiry
	assert.equal(codeTimeLeft(""), 0);
	assert.equal(codeTimeLeft(null), 0);
	assert.equal(codeTimeLeft(), 0);
	assert.equal(isCodeValid(""), false);
});

test("formatCodeTime", () => {
	assert.equal(formatCodeTime(0), "0:00");
	assert.equal(formatCodeTime(5), "0:05");
	assert.equal(formatCodeTime(60), "1:00");
	assert.equal(formatCodeTime(65), "1:05");
	assert.equal(formatCodeTime(600), "10:00");
	assert.equal(formatCodeTime(359), "5:59");
});

test("telegramStateLabel", () => {
	assert.equal(telegramStateLabel("connected"), "Connected");
	assert.equal(telegramStateLabel("starting"), "Starting");
	assert.equal(telegramStateLabel("error"), "Error");
	assert.equal(telegramStateLabel("off"), "Off");
	assert.equal(telegramStateLabel(""), "Off");
	assert.equal(telegramStateLabel(null), "Off");
});

test("shouldPollState", () => {
	assert.equal(shouldPollState("starting"), true);
	assert.equal(shouldPollState("connected"), false);
	assert.equal(shouldPollState("error"), false);
	assert.equal(shouldPollState("off"), false);
});

test("telegramStateTone", () => {
	assert.equal(telegramStateTone("connected"), "ok");
	assert.equal(telegramStateTone("starting"), "warn");
	assert.equal(telegramStateTone("error"), "warn");
	assert.equal(telegramStateTone("off"), "off");
	assert.equal(telegramStateTone(""), "off");
});
