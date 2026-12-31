# Chat

This page covers the step an agent's owner does: adding the **Chat**
capability so the agent can ask questions and get messages. For the full Chat walkthrough —
what Chat is, setup, testing, and troubleshooting — see [Chat](../chat.md).

The **Chat** capability lets a persistent agent ask its owner a question and
continue the work when the owner answers. It is useful for choices that belong
to the owner, missing information the agent cannot find, and decisions to make
before an action that cannot be undone. The owner can also [give the agent
something to do](../chat.md#give-an-agent-something-to-do) from the **Chat**
page or Telegram.

Agents with Chat can also ask each other, when you put them in a
[team](../teams.md).

## Enable Chat

Add **Chat** on the **Capabilities** step when you create or edit a persistent
agent. Chat requires AgentHive sign-in and the optional chat service to be
enabled by the administrator. It does not require the Toolbox. Chat is off by
default and is not available for task agents.

If Chat is unavailable in the capability list, ask an administrator to enable
`chat.enabled` in the [AgentHive chart](../../admin/install.md#optional-chat-service).

## Ask, wait and continue

Use `ah ask owner` for a question that needs an answer:

```sh
ah ask owner "Should I update the public API before the client?"
```

The agent asks one question at a time. It should give the options, explain the
tradeoffs, and recommend one. `ah ask owner` waits up to ten minutes for an
answer. If you want to ask early and work on independent tasks, add
`--no-wait`; the command prints a question number. Run `ah answer <number>`
when the work is ready to wait for the answer. Use `ah ask owner -` to read the
question text from standard input.

Claude Code starts `ah answer <number> --background` as a background command
and ends the turn. The command keeps waiting without using the model, and
continues the session with the answer. If it isn't running while the session is
open, the Chat page says so, and you can tell the agent in the terminal to run
`ah answer <number>`. Other agent types can end a turn after the
ten-minute wait; AgentHive continues the session when the answer arrives.

Use `ah tell owner "<note>"` for information that does not need a reply. Never
put credentials or other secrets in a question or note.

## What happens to a question

An open question is waiting for its owner. Once answered, AgentHive delivers
the answer to the session that asked. If that session has closed, AgentHive
continues it in a separate terminal tab. A custom agent definition without a
wake command can receive an answer while it is waiting, but AgentHive cannot
continue it later; the owner must tell it to run `ah answer <number>` in its
terminal.

The owner can dismiss a question. A dismissed question has no answer, and the
agent is not continued. A note is a one-way message and does not wait for a
reply.

Answered questions and notes are kept for the number of days configured by
the administrator. An open question stays until it is answered or dismissed.

## Security

Chat uses an instance API key so the agent can submit questions and wait for
answers. A Chat-only key can use the agent question routes and the common
`/api/version` and `/api/auth/me` routes. It cannot create, inspect or manage
child agents. See [Instance API keys](../../reference/security.md#instance-api-keys)
for the key's scope and lifecycle.
