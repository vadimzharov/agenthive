// Telegram in Chat: which state the button, the dialog and the settings card
// show. No React, no DOM.
export const LINK_POLL_MS = 3000; // while a code is shown
export const BOT_POLL_MS = 3000; // while the bot is starting
export const BOT_POLL_MAX = 60; // 3 minutes: a new token reaches the service within 2

// The Telegram entry of GET /api/chat/channels, or null if there's no bot.
export function telegramChannel(response) {
  const entry = (response?.channels || []).find((c) => c.channel === "telegram");
  return entry?.configured ? entry : null;
}

export function buttonLabel(channel) {
  if (!channel?.linked) return "Connect Telegram";
  return channel.blocked ? "Telegram: blocked" : `Telegram: ${channel.displayName}`;
}

// What the dialog shows: "linked", "blocked", "start", "code" or "expired".
export function dialogStep(channel, code, now = Date.now()) {
  if (channel?.linked) return channel.blocked ? "blocked" : "linked";
  if (!code) return "start";
  return secondsLeft(code, now) > 0 ? "code" : "expired";
}

export function secondsLeft(code, now = Date.now()) {
  const left = Math.floor((Date.parse(code?.expiresAt) - now) / 1000);
  return left > 0 ? left : 0;
}

export function formatSeconds(s) {
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

const STATES = { connected: ["Connected", "ok"], starting: ["Starting", "warn"], error: ["Error", "warn"] };

// The label and tone of the bot's state.
export function botState(state) {
  const [label, tone] = STATES[state] || ["Off", "off"];
  return { label, tone };
}
