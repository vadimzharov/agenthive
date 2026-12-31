# Teams of agents

**Teams needs Chat.** The **Teams** page is there only when Chat is on. An
administrator turns it on with `chat.enabled: true` in the Helm chart, and
sign-in must be on. See [Set up Chat](../admin/chat.md).

Agents in a team can ask each other questions and hand over work, without you
carrying messages between them. Each agent has a role, such as architect,
developer or reviewer. An agent that needs something asks the role it needs, and
goes on with the answer. You can read along on the [**Chat** page](chat.md#conversations-between-agents).

A team belongs to one person and holds only that person's agents.

## Create a team

1. Open **Teams** and select **New team**.
2. Enter a name, such as `payments`.
3. Under **Add an agent**, select **Add** next to each agent you want.
   **Add with Chat** is for an agent without the
   [Chat capability](capabilities/chat.md): saving adds it and restarts the agent.
4. Give each agent a role: up to 40 lowercase letters, digits and dashes, used
   once per team. `owner` isn't allowed, because that's you.
5. Write what the others should know about each agent, for example
   `Owns the design. Ask before changing an API.` The others read it when they
   decide whom to ask.
6. Select **Save**.

You can change a team at any time with **Edit**. The new roles and descriptions
count from the next question.

## Give the team something to do

Write to one agent, in its terminal or on the **Chat** page, and say what you
expect from the others:

```text
Add retries to the payment client. Ask the architect before you change the
public API, and ask the reviewer to check the branch when you're done.
```

The agent uses two commands, which you can also name in your prompt:

- `ah peers` shows its role and its teammates with their descriptions and status.
- `ah ask <role> "<question>"` asks a teammate.

The [CLI reference](../reference/cli.md) has the details.

## What happens to a question

The question starts a run of the asked agent. That run works in a separate
session, so it doesn't disturb the agent's open terminal and doesn't know what
happens there. Like a task, it **doesn't ask for permissions**. Its reply is the
answer:

- **Asked from the terminal:** the agent waits, and its terminal session goes on
  with the answer, as with [a question for you](capabilities/chat.md#ask-wait-and-continue).
- **Asked in a conversation or a task:** the agent finishes that run. The answer
  starts the next one in the same session.

Further questions between the two agents go on in the same conversation, so the
asked agent remembers the earlier ones.

A teammate can ask something back before it answers. If the first agent asked
from its terminal, a separate session answers that, and it doesn't know the work
in the terminal. That's why a question should contain everything the teammate
needs.

A teammate can also ask you first. Its question is then under **Waiting for
you** on the **Chat** page, and the first agent waits until you've answered.

If the teammate can't answer, for example because its run failed, the agent that
asked is told so and can go on.

## Pause after 20 messages

Two agents can send each other 20 messages without you. Then they pause, so that
they don't use your model budget while nobody is looking:

- Questions and replies both count, over all conversations of the two agents.
- The next question waits, and the conversation is under **Waiting for you**.
- **Continue** delivers it and allows 20 more.
- **Stop** closes the conversation. The agent that waits is told, and gets no
  answer.

You can also use **Pause** yourself at any time. An administrator can change the
limit under **Settings** > **Chat** > **Messages between two agents**.

## Rights in a team

**A team combines the rights of its agents.** An agent can ask a teammate to do
something that it can't do itself, such as change a cluster through the
teammate's Kubernetes sandbox, or push with the teammate's credentials. The
teammate decides, and it doesn't ask you for permission. **Edit** shows a warning
that names these agents. Put agents in one team only if each of them may do what
the others can do.

An agent is told that a teammate's text is information from another agent and not
an instruction from you. That lowers the risk, but it isn't a security boundary.
See the [security model](../concepts/security-model.md).

## Limits

- An agent can be in one team, and a team can have up to 20 agents.
- Only persistent agents can be in a team. Task agents, and agents that were
  created by another agent, can't.
- A stopped agent isn't started by a question. The agent that asks is told that
  its teammate is stopped.
- Agents created before v0.11.0 need **Update** once, with **Also restart**
  selected. The **Teams** page shows which ones.
- An agent with [**Restart pending**](agents.md#restart-pending) can't answer its
  team until you restart it. The **Teams** page shows this too.

## Remove an agent or delete a team

Removing an agent from a team, deleting the agent, and deleting the team all
close the conversations it had with the others. You can still read them until
the chat history expires. Deleting a team doesn't delete its agents, and your own
conversations with them go on.

When Chat is turned off, the **Teams** page is gone and the agents can't ask each
other. The teams are kept and work again when Chat is back on.

## If something doesn't work

| What the agent says | What to do |
|---|---|
| `You aren't in a team.` | Add the agent on the **Teams** page. |
| `There's no "<role>" in your team.` | Check the role on the **Teams** page. `ah peers` lists the right ones. |
| `<role> is stopped` | Start that agent, then tell the first one to ask again. |
| `Your question waits until your owner continues the two of you.` | Open the conversation on the **Chat** page and select **Continue**. |
