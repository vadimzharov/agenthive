import assert from "node:assert/strict";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CapabilityView } from "./CapabilityView.jsx";

const markup = renderToStaticMarkup(React.createElement(CapabilityView, {
  open: true,
  onOpenChange() {},
  capability: { id: "telegram", displayName: "Telegram", requires: { envCredentialKeys: ["TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID"] } },
}));
assert.match(markup, /TELEGRAM_BOT_TOKEN, TELEGRAM_CHAT_ID/);
