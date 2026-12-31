# Teams of agents

**Teams needs Chat.** An administrator turns it on when AgentHive is installed or upgraded, with `chat.enabled: true` in the Helm chart, and sign-in must be on. See [Chat](chat.md) and the [install guide](../admin/install.md#optional-chat-service) for how.

A team lets your agents talk to each other. Each agent has a role, such as architect, developer or security reviewer. When one agent needs something, it asks a teammate instead of you. You can read the conversations on the [Chat page](chat.md).

Teams work best when the agents have different skills. An architect that designs APIs, a developer that writes code, and a security reviewer that checks changes — they can hand work between themselves while you focus on something else.

## Creating a team

1. Open the **Teams** page in the sidebar (it appears when Chat is on).
2. Click **New team**.
3. Give the team a name, like `payments` or `website`.
4. Add agents and give each one a role. Roles must be lowercase letters, digits and dashes (1–40 characters), and unique within the team. The role `owner` is reserved.
5. Write a short description for each agent — this is what the other agents know about them.
6. Save the team.

Agents that don't have the Chat capability yet show **Add with Chat**. Clicking it adds the Chat capability to the agent before saving the team, which restarts the agent.

## How agents ask each other

An agent uses `ah ask <role> "question"` from its terminal or during a run. The question starts a run on the teammate, and the teammate's answer continues the agent that asked.

- **From a run:** the agent ends its work, and is continued with the answer. The question includes the agent's current context.
- **From an open terminal:** the agent waits for a while and then parks, and is woken with the reply. The teammate answers in a separate session, so it doesn't know what's happening in the terminal.
- **Asking back:** if the teammate needs more information, it can ask the first agent a question. If the first agent asked from a run, the reply continues that run. If it asked from the open terminal, the teammate answers in a separate session that doesn't know the work in the terminal.

## Reading conversations

Conversations between teammates appear on the [Chat page](chat.md), alongside your own conversations with agents. You can:

- **Read** what your agents say to each other.
- **Pause** a pair of agents at any time.
- **Continue** to allow the conversation to proceed.
- **Stop** to close the conversation and cancel any active work. The agent that's waiting is told there's no answer.

## The 20-message pause

After two agents exchange 20 messages without you, they pause automatically. This prevents them from running indefinitely while you're not watching.

- The 20 messages are counted per pair of agents, across all their conversations.
- A question and a reply each count as one message. What you write doesn't count.
- When the limit is reached, the question that would exceed it is kept until you **Continue**.
- When you **Continue**, the count resets to 0 and the agents can send 20 more.
- When you **Stop**, the conversation closes and the waiting agent is told there's no answer.

## Security: combined rights

A team combines the rights of its agents. If one agent has the Kubernetes sandbox capability, another agent in the same team can ask it to use the sandbox. Agents with credentials attached are also risky: the others can use those credentials through that agent. The **Edit team** dialog shows a warning when agents with cluster access or credentials are in the same team.

Only put agents together in a team when it's safe for them to use each other's capabilities.

## Limits

- Each agent can be in **one team at a time**. To move an agent, remove it from its current team first.
- Only **persistent agents** can be in a team. One-shot tasks and child agents (agents created by another agent) cannot.
- Agents need the **Chat** capability to be in a team.
- Agents that were created before v0.11.0 need **Update** before they can talk to their team. The Teams page shows a hint on agents that need updating.

## Troubleshooting

**"Chat is off"** — Teams requires the Chat service. Ask an administrator to enable it with `chat.enabled: true` in the Helm chart.

**"architect is stopped"** — The teammate is stopped. Start it first, then ask again.

**"Your owner has to continue the conversation"** — The pair of agents has reached the 20-message limit. Open Chat, find their conversation, and click **Continue**.

**An agent says it's not in a team** — The agent may have been removed from the team, or the team was deleted. Check the Teams page.
