# Telegram

The Telegram capability lets an agent send one-way messages, photos and
documents to a configured Telegram chat. It is useful when a task finishes or
fails, the agent is blocked, or it needs a human decision. Messages leave the
cluster and are delivered to Telegram's servers.

This is outbound only: the agent cannot read replies from the chat. To answer
your agents' questions in Telegram, use [Chat](../chat-telegram.md), which has
its own bot. Every
message and photo or document caption starts with `From: <agent name>` so
recipients can tell which agent sent it.

Setting it up takes about five minutes. You do steps 1 to 4 once, and only step 5
for each agent:

1. [Create a bot](#1-create-a-bot) and copy its token.
2. [Send the bot a message](#2-send-the-bot-a-message). This is the step people
   forget.
3. [Find your chat ID](#3-find-your-chat-id).
4. [Save both in AgentHive](#4-save-both-in-agenthive).
5. [Give Telegram to an agent](#5-give-telegram-to-an-agent) and test it.

## Set up a Telegram bot {#set-up-a-telegram-bot}

### 1. Create a bot

A bot is a Telegram account that a program controls. Your agents send their
messages through it. You create one by chatting with Telegram's own bot,
BotFather:

1. In Telegram, open [@BotFather](https://t.me/BotFather). Check the name and the
   verified badge, because there are imitations.
2. Send `/newbot`.
3. Send a **name**, which is what you'll see in your chat list, for example
   `My AgentHive`.
4. Send a **username**. It must be unique and end in `bot`, for example
   `example_agenthive_bot`.

BotFather replies with a **token** that looks like `123456789:ABCdef...`. Copy
it. Anyone who has the token can send messages as your bot, so treat it like a
password.

You can use one bot for all your agents. Each message starts with the name of the
agent that sent it.

### 2. Send the bot a message

**A bot can't write to you first.** Until you start the conversation, it can't
send you anything and you can't find your chat ID.

- **For messages to you:** open your new bot from the link in BotFather's reply,
  press **Start**, and send it any message, such as `hi`.
- **For messages to a group:** add the bot to the group, then send
  `/start@example_agenthive_bot` there, with your bot's username. An ordinary
  message isn't enough, because by default a bot in a group sees only commands.

### 3. Find your chat ID

The chat ID tells the bot where to send messages. Run this in a terminal (bash or
zsh) on your computer, and paste the token when it asks. Nothing appears while
you paste, and the token stays out of your shell history:

```sh
printf 'Bot token: '; read -rs TOKEN; echo
printf 'url = "https://api.telegram.org/bot%s/getUpdates"\n' "$TOKEN" |
  curl -sS -K - | grep -o '"chat":{"id":-*[0-9]*' | sort -u
```

It prints a line like `"chat":{"id":12345678`. The number is your chat ID.

- **Group chat IDs are negative.** Keep the minus sign.
- **It printed nothing?** Send the bot another message and run the second command
  again. If there's still nothing, see [Troubleshooting](#troubleshooting).

Now check that the bot can reach you. In the same terminal, put your chat ID in
place of `12345678`:

```sh
printf 'url = "https://api.telegram.org/bot%s/sendMessage"\n' "$TOKEN" |
  curl -sS -K - -d chat_id=12345678 -d text='Hello from my bot'
```

The message should arrive in Telegram. When you're done, run `unset TOKEN`.

### 4. Save both in AgentHive

On the **Credentials** page, choose **New env bundle**. Name it, for example
`telegram`, and add these two keys, spelled exactly like this:

| Key | Value |
|---|---|
| `TELEGRAM_BOT_TOKEN` | The token from BotFather |
| `TELEGRAM_CHAT_ID` | The chat ID, with the minus sign if it has one |

### 5. Give Telegram to an agent {#5-give-telegram-to-an-agent}

In the create or edit dialog, do both:

1. On the **Capabilities** step, add **Telegram**.
2. On the **Credentials** step, click **Add env secret** and pick the credential
   from step 4.

If you forget the credential, the Telegram row turns red and names the missing
keys, and you can't create or save the agent. Its **How to set this up** link
opens this guide at the bot setup steps.

![Capabilities step with Telegram added and the two missing credential keys named on its row](../../images/telegram-capability.png)

If you added it to a running agent, restart the agent when it shows **Restart
pending**. Then ask it:

```text
Send me a test message on Telegram.
```

After that, tell the agent when you want to hear from it, for example "message me
on Telegram when the tests pass or if you need a decision".

To remove Telegram later, remove the capability before the credential, or both in
the same edit.

## Troubleshooting {#troubleshooting}

The agent sees Telegram's error when a message fails. Ask it what the error was.

| What you see | Why, and what to do |
|---|---|
| No chat ID in step 3 | The bot has no recent messages. Send it a new one. In a group, send the `/start@...` command. If another program already uses this bot, it may collect the messages first, so create a separate bot. |
| `Unauthorized` | The token is wrong or was revoked. Copy it again from BotFather. |
| `chat not found` | The chat ID is wrong, often because of a missing minus sign, or you haven't messaged the bot yet. |
| `bot can't initiate conversation with a user` | Open the bot and press **Start**. |
| `bot was blocked by the user` | Unblock the bot in Telegram. |
| `group chat was upgraded to a supergroup chat` | The group has a new chat ID. Find it again with step 3 and save it in the credential. |

After you change the credential, run **Update** on each agent that uses it, and
restart the agent when it shows **Restart pending**.

## What the skill tells the agent

The built-in Telegram skill instructs the agent to:

- Use Telegram only when the task finishes or fails, the agent is blocked, or
  a decision is needed.
- Send one short message; do not send progress updates.
- Never send secrets, credentials, or credential file contents.
- Keep messages within **4096 characters**, including the sender prefix (send
  longer text as a file).
- Keep captions within **1024 characters**, including the sender prefix, files
  within **50 MB**, and photos within **10 MB**.
- On a 429 (rate-limited) response, wait for Telegram's `retry_after` value
  before retrying.

The skill provides shell helpers (`telegram_message`, `telegram_photo`,
`telegram_document`) that feed the bot token to `curl` through standard
input, so it doesn't appear in a process list, and that don't print it. The
agent itself can read the token, like any environment credential you attach.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent and task
- **Toolbox**: yes (the Telegram skill uses `curl`)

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
