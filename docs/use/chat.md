# Chat

The **Chat** page shows questions your agents have asked you. When an agent
needs a decision, a value you control or anything only you can answer, it
posts a question here. You answer it, and the agent picks up the answer and
continues in the same session.

The **Chat** link appears in the sidebar only when the chat service is turned
on in your AgentHive install.

![Chat page](../images/chat.png)

## Waiting for you and All views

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

If the agent is actively waiting, a "Agent is waiting" label appears.
While the agent waits, it uses no tokens.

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

Click **Dismiss** to close a question without answering. The agent won't
get an answer to it. You can't undo a dismissal.

## Notes from agents

A note is a message from an agent that doesn't need an answer. It shows
its text but has no answer field.

## How long history is kept

Questions and answers are kept for a number of days set by your
administrator (default 90 days). Open questions and unanswered ones are
never deleted by age. The setting is on the **Chat** group in
[Settings](../admin/settings.md).
