// Telegram chat channel: pure helpers for the UI.
// No React, no DOM.

// CODE_EXPIRY_MS: 10 minutes (same as the server).
export const CODE_EXPIRY_MS = 10 * 60 * 1000;

// CODE_POLL_MS: how often to poll GET /api/chat/channels while the code is shown.
export const CODE_POLL_MS = 3000;

// TELEGRAM_STATE_POLL_MS: how often to poll the Telegram state while it's starting.
export const TELEGRAM_STATE_POLL_MS = 3000;

// TELEGRAM_STATE_POLL_MAX_MS: max time to poll for "starting" state.
export const TELEGRAM_STATE_POLL_MAX_MS = 60 * 1000;

// Which link state the UI is in.
//   "none"      – not linked
//   "linked"    – linked
//   "blocked"   – linked but the user blocked the bot in Telegram
//   "expired"   – the code has expired (only relevant when a code is active)
export function linkState(channels) {
	const entry = (channels || []).find((c) => c.channel === "telegram");
	if (!entry || !entry.linked) return "none";
	if (entry.blocked) return "blocked";
	return "linked";
}

// Whether the Telegram channel is configured (an admin set a bot token).
export function isConfigured(channels) {
	const entry = (channels || []).find((c) => c.channel === "telegram");
	return !!entry?.configured;
}

// The linked Telegram display name, like "@alice".
export function linkedDisplayName(channels) {
	const entry = (channels || []).find((c) => c.channel === "telegram");
	return entry?.linked ? entry.displayName : "";
}

// Seconds remaining on a code (0 or negative means expired).
export function codeTimeLeft(expiresAt) {
	if (!expiresAt) return 0;
	return Math.max(0, Math.floor((new Date(expiresAt).getTime() - Date.now()) / 1000));
}

// Whether the code is still valid.
export function isCodeValid(expiresAt) {
	return codeTimeLeft(expiresAt) > 0;
}

// Format seconds as "M:SS".
export function formatCodeTime(seconds) {
	const m = Math.floor(seconds / 60);
	const s = seconds % 60;
	return `${m}:${String(s).padStart(2, "0")}`;
}

// Telegram state label for display in Settings.
//   "off"       – bot token not set or bot not running
//   "starting"  – bot is starting up
//   "connected" – bot is connected and processing messages
//   "error"     – bot encountered an error
export function telegramStateLabel(state) {
	switch (state) {
		case "connected": return "Connected";
		case "starting": return "Starting";
		case "error": return "Error";
		case "off":
		default: return "Off";
	}
}

// Whether the state should be polled (only while "starting").
export function shouldPollState(state) {
	return state === "starting";
}

// Tone for the StatusBadge component based on the Telegram state.
export function telegramStateTone(state) {
	switch (state) {
		case "connected": return "ok";
		case "starting": return "warn";
		case "error": return "warn";
		case "off":
		default: return "off";
	}
}
