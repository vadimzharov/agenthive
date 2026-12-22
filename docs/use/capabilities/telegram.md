# Telegram

The Telegram capability lets an agent send one-way messages, photos and
documents to a configured Telegram chat. It is useful when a task finishes or
fails, the agent is blocked, or it needs a human decision. Messages leave the
cluster and are delivered to Telegram's servers.

This is outbound only: the agent cannot read replies from the chat. Every
message and photo or document caption starts with `From: <agent name>` so
recipients can tell which agent sent it.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent and task
- **Toolbox**: yes (the Telegram skill uses `curl`)

## Set up a Telegram bot

1. Open a chat with [@BotFather](https://t.me/BotFather) on Telegram and send
   `/newbot`. Follow the prompts to choose a name and username for your bot.
   BotFather will give you a **bot token** (e.g. `123456789:ABCdef...`).

2. Open your new bot in Telegram and press **Start**, then send it any message.
   (A bot cannot write the first message, so you must start the conversation.)

3. Find your **chat ID**. Call the Telegram API from a browser or terminal:

   ```
   https://api.telegram.org/bot<YOUR_TOKEN>/getUpdates
   ```

   Look for `"chat":{"id":12345678}` in the response. That number is your
   chat ID. **Warning:** this URL contains your bot token and will stay in
   your browser history.

   If the result is empty, send the bot another message and reload the page.

   A group chat works too. Add your bot to the group, send
   `/start@your_bot_username` there (by default, a bot in a group sees only
   commands), and reload the page. Group chat IDs are negative: keep the minus
   sign.

## Create the environment credential

On the **Credentials** page, choose **New env bundle** and add these two
keys:

| Key | Value |
|---|---|
| `TELEGRAM_BOT_TOKEN` | The bot token from BotFather |
| `TELEGRAM_CHAT_ID` | The chat ID from `getUpdates` |

## Attach the capability

On the **Capabilities** step of the create or edit dialog, add **Telegram**.
Then attach the environment credential you just created on the **Credentials**
step. The agent must have both the Telegram capability and the credential
attached; creating or saving without the required keys is refused with an
error that names the missing keys.

![Capabilities step with Telegram added and the two missing credential keys named on its row](../../images/telegram-capability.png)

Detaching the credential from an agent that still has Telegram is refused
too. Remove the capability in the same edit, or before it.

## What the skill tells the agent

The built-in Telegram skill instructs the agent to:

- Use Telegram only when the task finishes or fails, the agent is blocked, or
  a decision is needed.
- Send one short message; do not send progress updates.
- Never send secrets, credentials, or credential file contents.
- Keep messages within **4096 characters**, including the sender prefix (send
  longer text as a file).
- Keep captions within **1024 characters**, including the sender prefix, files
  within **50 MB**, and
  photos within **10 MB**.
- On a 429 (rate-limited) response, wait for Telegram's `retry_after` value
  before retrying.

The skill provides shell helpers (`telegram_message`, `telegram_photo`,
`telegram_document`) that feed the bot token to `curl` through standard
input, so it doesn't appear in a process list, and that don't print it. The
agent itself can read the token, like any environment credential you attach.

## Revoking a leaked token

If your bot token is exposed, go to @BotFather and send `/revoke` for that
bot. This generates a new token; the old one stops working immediately. Save
the new token in the credential, then run **Update** on each agent that uses
it and restart the agent when it shows **Restart pending**.

## Fleet settings

The Telegram capability has one fleet setting: **Hive label** (default
`TG`, up to 6 characters). Administrators can change it on the Harness page
under **Capabilities → Telegram → Fleet settings**.

## Egress

The Telegram capability declares egress to `api.telegram.org` (TCP 443)
and Telegram's published IP address ranges (TCP 443).
These connections are internal to the capability: they are always allowed
under **Restricted** egress, regardless of the agent's presets.

If you upgrade an existing install and the Telegram capability was edited
before the upgrade, use **Reset to built-in** on the Harness page to get
the host rule.

## See also

- [Credentials](../credentials.md): creating environment credentials
- [Security reference](../../reference/security.md#telegram-capability): what
  leaves the cluster and what is kept write-only
