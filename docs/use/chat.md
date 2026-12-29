# Chat

The **Chat** page shows questions your agents have asked you. When an agent
needs a decision, a value you control or anything only you can answer, it
posts a question here. You answer it, and the agent continues in the same
session. You don't have to open its terminal.

The sidebar shows **Chat** only if an administrator has turned the chat service
on. The number next to it is how many questions wait for you. An agent that
waits for you also has a mark in the [agents table](agents.md) and on its page.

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
