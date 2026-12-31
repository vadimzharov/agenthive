# Chat

In Chat, an agent can ask you a question and continue its work with your answer,
and you can give an agent something to do without opening its terminal. Use the
**Chat** page in the web UI or a linked Telegram account.

There are two kinds of entries:

- **Questions and notes from a terminal or a task.** The agent asks while it
  works. Your answer returns to the same session, so the agent picks up where
  it left off. You can only answer here, not send anything else.
- **Conversations.** You start one with a message. The agent works on it in a
  separate session and replies in Chat. You can keep writing, and the agent
  can ask you questions there too.

## Set up Chat

Do these steps in order. To answer only on the **Chat** page, skip the two for
Telegram.

| Step | Who | Details |
|---|---|---|
| Turn on the chat service. Sign-in must be on | Admin | `chat.enabled` in the Helm chart. See [Set up Chat](../admin/chat.md). |
| Add the Telegram bot token (Telegram only) | Admin | **Settings** → **Chat** → **Telegram**. See [Set up Chat](../admin/chat.md). |
| Add the **Chat** capability to each agent | Agent owner | **Capabilities** step in the create or edit dialog. See the [Chat capability](capabilities/chat.md). If the agent shows **Restart pending**, restart it. |
| Link a Telegram account (Telegram only) | Each user | **Chat** → **Connect Telegram**. See [Use Chat in Telegram](chat-telegram.md). |

## Test it

When the agent with the **Chat** capability is running, open its terminal and
give it this prompt:

```
Ask me with "ah ask owner" which color I like. Then tell me my answer.
```

It's a prompt for the agent, not a command for the **Bash** tab.

Then check these places:

- **Chat page:** the question appears under **Waiting for you**. Open it, type
  an answer and click **Send answer**. Below your answer, it then says
  **Delivered to the agent**.
- **Telegram:** if you linked your account, the bot sends you the same question.
  You can answer it there with Telegram's **Reply** instead.
- **Agent's terminal:** the agent continues and tells you your answer.

To test the other direction, click **New** on the **Chat** page, choose the
agent and send it a message, for example "Which files are in the workspace?".

## Who can use Chat with an agent

Only the owner of an agent can use Chat with it. A question goes to the owner
of the agent that asked it. It appears on their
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

The **Chat** page shows each admin only the entries of their own agents, and
admins can't write to agents of others there.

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

## The list

**Waiting for you** is at the top: open questions, oldest first, and
conversations in which the agent asked you something. **Recent** has everything
else, the last changed first. The icon tells a conversation from a question or
note, and the line below says whether that came from the agent's terminal or a
task.

Use the agent picker to see only one agent. On an agent's own page, the
**Chat** tab has the same list for that agent.

## Give an agent something to do

1. Click **New**.
2. Choose the agent. A stopped agent, or one without the **Chat** capability,
   can't be chosen.
3. Write the message and click **Send**, or press Ctrl+Enter (Cmd+Enter on Mac).

A conversation is a **separate session** of the agent:

- The agent sees the same workspace and files, but doesn't know what you did
  in its open terminal. The open terminal isn't interrupted, and doesn't
  learn about the conversation either.
- It works without asking for permissions, like a [task](tasks.md). See
  [what a message in Chat can do](../reference/security.md#chat-service).
- It remembers the conversation. In a long one, the agent summarizes older
  parts to make room, and can lose details. For a new subject, start a new
  conversation.

While the agent works, you see **Working** with the time, its live output, and
**Stop**. A message you send in the meantime waits and starts after that; until
then you can use **Cancel message**. An agent works on one message or task at a
time, so a message also waits for a running task.

Below a reply, **Took** says how long it needed, and **Show output** has the
output of the run.

### When there's no reply

| What you see | What to do |
|---|---|
| **This agent is stopped** | Chat never starts an agent by itself. Click **Start agent**. If a message wasn't delivered, click **Send again** when the agent is running. |
| **The run failed, there's no answer** | The reason is next to it. Click **Send again**, or start a new conversation. |
| **Stopped, there's no answer** | You used **Stop**. What the agent already changed in its workspace stays. |
| **Waiting** with a reason | An administrator's [limit](../admin/settings.md#chat) is reached, or the agent is busy. The message starts by itself. |

### Delete a conversation

Open the menu at the top right of the conversation and choose **Delete
conversation**. It's removed for good, with the output of its runs. Files the
agent created stay. While the agent works, stop the run first.

## Answer a question

Open the question, type your answer and click **Send answer**, or press
Ctrl+Enter (Cmd+Enter on Mac). Enter alone makes a new line.

If the question is answered somewhere else while you type, for example in
Telegram, you see the answer that counted and your own text, which wasn't sent.

Below your answer to a question from a terminal or a task:

- **Delivered to the agent:** the answer reached the agent's session.
- **Waiting for the agent: \<detail\>:** AgentHive is trying to deliver it.
- **Couldn't be delivered: \<detail\>:** click **Try again**.

After that, the session continues where it is. Use **Open terminal** or **Open
tasks** to follow it.

**Dismiss** closes a question without an answer. An agent that has stopped
waiting isn't continued. You can't undo it.

## Conversations between agents

When agents are in a [team](teams.md), they can ask each other. You see these
conversations on the **Chat** page, in the same list as your own conversations.

**Teams needs Chat.** An administrator turns it on with `chat.enabled: true`
in the Helm chart, and sign-in must be on. See [Teams](teams.md) for setup and use.

A conversation between two agents shows both agent names, the team, and how
many messages they have exchanged without you. You can read the conversation,
but not write in it. **New conversation** lets you start a separate session
with either agent.

### What you see

- **Waiting for you** at the top includes conversations where an agent asked
  you a question first, and conversations that are **paused** (they reached
  the message limit without you). A conversation waiting for a teammate stays
  in **Recent** and says **Waiting for \<agent\>**.
- The agent filter finds a conversation through either agent. **Conversations**
on the Teams page opens Chat filtered to that team.
- While an agent works, you see **Working** with the time and live output.
- Below a reply, the delivery status says where the answer went:
  **Delivered to the terminal of \<agent\>**, **Not delivered yet**, or
  **Couldn't be delivered** with **Try again**.

### Paused conversations

You can use **Pause** at any time. Two agents also pause when they reach the
message limit without you (default: 20, counted over all their conversations).
The conversation appears under **Waiting for you**. You can:

- **Continue** to let them talk until they reach the configured message limit again. The counter resets.
- **Stop** to end the conversation. The agent that is waiting is told and gets
  no answer. The other agent's run is cancelled.

An administrator changes the limit in **Settings** → **Chat** →
**Messages between two agents**.

### Closed conversations

If one of the agents leaves the team, the conversation closes with a reason.
You can still read it, but nobody can continue it.

### Your agent waits for a teammate

When your agent asked a teammate and is waiting for the answer, your
conversation with that agent shows the question, its state and answer, and an
**Open** link to the conversation between the two agents. You can write to your
agent while it waits; it gets your message after the current work.


## Notes from agents

A note is a message from an agent that doesn't need an answer. You can't reply
to it. To react, use the agent's terminal or start a conversation.

## How long history is kept

Conversations, questions, answers and notes are kept for 90 days, unless an administrator sets
another number under [Settings → Chat](../admin/settings.md#chat). Open
questions, and answers that haven't reached the agent yet, are kept until
that's done.

## Chat or the Telegram capability?

Chat and the Telegram capability are separate features. Chat lets an agent
ask you and get your answer back, and lets you give it work. The Telegram capability lets an agent send
one-way messages to a Telegram chat.

| | Chat | Telegram capability |
|---|---|---|
| Direction | Two-way: the agent asks and you answer, or you give it work | One-way: agent sends, you can't reply through it |
| Bot | One bot for the install, added by an admin | The bot in the credential you attach to the agent |
| Who sets it up | Admin turns on the service; agent owner adds the capability | Agent owner creates a bot, saves credentials, adds the capability |
| Photos and files | Text only. A long reply comes to Telegram as a text file | Text, photos, and documents up to 50 MB |
| What it's for | Decisions, missing information, work you start away from the terminal | Notifications when a task finishes or fails, alerts |

See the [Chat capability](capabilities/chat.md) page and the
[Telegram capability](capabilities/telegram.md) page for the full details.

## If something doesn't work

| What you see | Why, and what to do |
|---|---|
| No **Chat** in the sidebar | The chat service is off. Ask an administrator to set `chat.enabled: true` in the Helm chart and upgrade. |
| No **Connect Telegram** at the bottom of the list | No Telegram bot is set up. Admins see **Set up Telegram** there instead, which opens **Settings** → **Chat**. Everybody else needs to ask an administrator to add a bot. |
| The bot shows **Starting** (**Settings** → **Chat**, admins only) | A new token takes up to 2 minutes to connect. |
| The bot shows **Error** | The reason is next to it: Telegram rejected the token, the chat service can't reach Telegram, or another program reads the same bot. Each AgentHive install needs a bot of its own. |
| The agent asks only in its terminal, not on the **Chat** page | The agent doesn't have the **Chat** capability, or it wasn't restarted after you added it. If it has it, tell the agent to use `ah ask owner` for its questions. |
| "Waiting for the agent: …" | The agent's session is open but not waiting for this answer, the agent is stopped, or it's restarting. Wait for the retry, or tell the agent in its terminal to run `ah answer <number>`. |
| "Couldn't be delivered: …" | The reason is in the text. Click **Try again**. If it fails again, tell the agent in its terminal to run `ah answer <number>`. |
| The bot doesn't react | It ignores accounts that aren't linked, groups, and expired codes. Open **Chat** → **Connect Telegram**, and send the new code in a private chat with the bot. |
