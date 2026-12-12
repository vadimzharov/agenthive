# Telegram

The Telegram capability lets an agent send one-way messages, photos and
documents to a configured Telegram chat. It is useful when a task finishes or
fails, the agent is blocked, or it needs a human decision. Messages leave the
cluster and are delivered to Telegram's servers.

This is outbound only: the agent cannot read replies from the chat.

## Prerequisites

- **Agent type**: all types (opencode, Claude Code, Codex)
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

   A group chat works too. Add your bot to the group and have someone send a
   message. Group chat IDs are negative numbers.

## Create the environment credential

On the **Credentials** page, create a new **env** credential with these two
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

If you remove the credential or detach it from an agent that has Telegram
enabled, the edit is refused. To remove the capability, turn Telegram off
first, then detach the credential.

## What the skill tells the agent

The built-in Telegram skill instructs the agent to:

- Use Telegram only when the task finishes or fails, the agent is blocked, or
  a decision is needed.
- Send one short message; do not send progress updates.
- Never send secrets, credentials, or credential file contents.
- Keep messages within **4096 characters** (send longer text as a file).
- Keep captions within **1024 characters**, files within **50 MB**, and
  photos within **10 MB**.
- On a 429 (rate-limited) response, wait for Telegram's `retry_after` value
  before retrying.

The skill provides shell helpers (`telegram_message`, `telegram_photo`,
`telegram_document`) that feed the bot token to `curl` through standard
input, so it never appears in a process list or the agent's output.

## Revoking a leaked token

If your bot token is exposed, go to @BotFather and send `/revoke` for that
bot. This generates a new token; the old one stops working immediately.

## Fleet settings

The Telegram capability has one fleet setting: **Hive label** (default
`TG`, up to 6 characters). Administrators can change it on the Harness page
under **Capabilities → Telegram → Fleet settings**.

## See also

- [Credentials](../credentials.md): creating environment credentials
- [Security reference](../../reference/security.md#telegram-capability): what
  leaves the cluster and what is kept write-only
