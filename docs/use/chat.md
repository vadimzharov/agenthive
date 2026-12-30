# Chat

Chat lets an agent ask you a question and continue its work with your answer.
The agent asks from its terminal; you answer on the **Chat** page in the web UI
or in a linked Telegram account. The answer returns to the same agent session,
so the agent picks up where it left off.

**You can't start a conversation in Chat.** Only the agent can, by asking you
something. To give an agent work, use its terminal or create a
[task](tasks.md).

## Set up Chat

Do these steps in order. To answer only on the **Chat** page, skip the two for
Telegram.

| Step | Who | Details |
|---|---|---|
| Turn on the chat service. Sign-in must be on | Admin | `chat.enabled` in the Helm chart. See [Set up Chat](../admin/chat.md). |
| Add the Telegram bot token (Telegram only) | Admin | **Settings** → **Chat** → **Telegram**. See [Set up Chat](../admin/chat.md). |
| Add the **Chat** capability to each agent | Agent owner | **Capabilities** step in the create or edit dialog. See the [Chat capability](capabilities/chat.md). If the agent shows **Restart pending**, restart it. |
| Link a Telegram account (Telegram only) | Each user | **Chat** → **Connect Telegram**. See [Answer questions in Telegram](chat-telegram.md). |

## Test it

When the agent with the **Chat** capability is running, open its terminal and
give it this prompt:

```
Ask me with "ah ask owner" which color I like. Then tell me my answer.
```

It's a prompt for the agent, not a command for the **Bash** tab.

Then check these places:

- **Chat page:** the question appears under **Waiting for you**. Type an answer
  and click **Send answer**. The card then says **Delivered to the agent**.
- **Telegram:** if you linked your account, the bot sends you the same question.
  You can answer it there with Telegram's **Reply** instead.
- **Agent's terminal:** the agent continues and tells you your answer.

## Who gets a question

A question goes to the owner of the agent that asked it. It appears on their
**Chat** page and, if they linked Telegram, in their private chat with the
bot. Other users don't see it.

All users in the AgentHive install share the same Telegram bot. When you link
your Telegram account with the **Connect Telegram** button, a one-time code
ties that Telegram account to your AgentHive user. After that, each user has
their own private chat with the bot.

The answer goes back to the agent and the session that asked. The first answer
counts, whether it comes from the web UI or Telegram.

After an agent changes owner, its questions belong to the new owner. An open
question that was already on the old owner's **Chat** page isn't sent again to
the new owner's Telegram; it appears on the new owner's **Chat** page.

The **Chat** page shows each admin only the questions of their own agents.

### Example

Alice and Bob both use the same AgentHive install. The admin has configured
one Telegram bot.

- Alice creates an agent `dev-bot` and adds the **Chat** capability. She links
  her Telegram account.
- Bob creates an agent `review-bot` and adds the **Chat** capability. He links
  his Telegram account.
- `dev-bot` asks a question. Alice sees it on her **Chat** page and in her
  Telegram chat. Bob does not.
- `review-bot` asks a question. Bob sees it on his **Chat** page and in his
  Telegram chat. Alice does not.

## Waiting for you and All

The **Waiting for you** tab shows only open questions, oldest first. The
**All** tab shows every question and answer, newest first, with **Load more**
at the bottom.

Use the agent picker to filter questions to a specific agent.

## Answering a question

Each open question shows:

- Its number, the agent's name (click to open the agent's terminal), and
  how long ago it was asked
- The agent's text
- A text field for your answer

Type your answer and click **Send answer**, or press Ctrl+Enter (Cmd+Enter
on Mac). Enter alone makes a new line.

If you start typing and the question is answered somewhere else, the card
stays with your text and shows the answer that counted.

## What happens after you answer

An answered question shows:

- Your answer text
- Who answered and through which channel (Web, or Telegram)
- Delivery status:
  - **Delivered to the agent** — the answer reached the agent's session
  - **Waiting for the agent: \<detail\>** — AgentHive is trying to deliver it
  - **Couldn't be delivered: \<detail\>** — delivery failed. Click **Try
    again** to retry

## Dismissing a question

Click **Dismiss** to close a question without answering. An agent that has
stopped waiting isn't continued. You can't undo a dismissal.

## Notes from agents

A note is a message from an agent that doesn't need an answer. It shows
its text but has no answer field.

## How long history is kept

Questions, answers and notes are kept for 90 days, unless an administrator sets
another number under [Settings → Chat](../admin/settings.md#chat). Open
questions, and answers that haven't reached the agent yet, are kept until
that's done.

## Chat or the Telegram capability?

Chat and the Telegram capability are separate features. Chat lets an agent
ask you and get your answer back. The Telegram capability lets an agent send
one-way messages to a Telegram chat.

| | Chat | Telegram capability |
|---|---|---|
| Direction | Two-way: agent asks, you answer | One-way: agent sends, you can't reply through it |
| Bot | One bot for the install, added by an admin | The bot in the credential you attach to the agent |
| Who sets it up | Admin turns on the service; agent owner adds the capability | Agent owner creates a bot, saves credentials, adds the capability |
| Photos and files | Text only | Text, photos, and documents up to 50 MB |
| What it's for | Decisions, missing information, blocking questions | Notifications when a task finishes or fails, alerts |

See the [Chat capability](capabilities/chat.md) page and the
[Telegram capability](capabilities/telegram.md) page for the full details.

## If something doesn't work

| What you see | Why, and what to do |
|---|---|
| No **Chat** in the sidebar | The chat service is off. Ask an administrator to set `chat.enabled: true` in the Helm chart and upgrade. |
| No **Connect Telegram** button | The admin hasn't added a Telegram bot token yet. Ask them to go to **Settings** → **Chat** → **Telegram** and enter a bot token. |
| The bot shows **Starting** (**Settings** → **Chat**, admins only) | A new token takes up to 2 minutes to connect. |
| The bot shows **Error** | The reason is next to it: Telegram rejected the token, the chat service can't reach Telegram, or another program reads the same bot. Each AgentHive install needs a bot of its own. |
| The agent asks only in its terminal, not on the **Chat** page | The agent doesn't have the **Chat** capability, or it wasn't restarted after you added it. If it has it, tell the agent to use `ah ask owner` for its questions. |
| "Waiting for the agent: …" | The agent's session is open but not waiting for this answer, the agent is stopped, or it's restarting. Wait for the retry, or tell the agent in its terminal to run `ah answer <number>`. |
| "Couldn't be delivered: …" | The reason is in the text. Click **Try again**. If it fails again, tell the agent in its terminal to run `ah answer <number>`. |
| The bot doesn't react | It ignores accounts that aren't linked, groups, and expired codes. Open **Chat** → **Connect Telegram**, and send the new code in a private chat with the bot. |
