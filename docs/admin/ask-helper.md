# Set up Ask helper

With [Ask helper](../use/ask-helper.md), users ask questions about the page they
are on. A normal AgentHive agent answers them from the built-in documentation.
You create that agent and select it in **Settings**.

## Create and select the helper

1. Open **Agents**, click **New instance**, choose **From template** and pick
   **AgentHive helper**.
2. Enter a name and choose the model access: a credential with the key and, if the
   key belongs to a gateway, that **LLM gateway**. Click **Create**.
3. When the agent is **Running**, open **Settings → Ask helper**, select it under
   **Helper agent** and save.

Until a helper is selected, only admins see the **Ask helper** button. It shows
these steps.

The button appears in the page headers for Agents, Templates, Repositories,
Saved configs, Webhooks, API keys, Credentials, Images, Harness, Network,
Settings and Chat. Images keeps the button on all three tabs. Template and agent
dialogs also show it for the current step. After you save a helper in Settings,
open pages update the button without a reload.

On the Chat page, the helper receives Chat on, off or unavailable; whether the
Telegram bot is configured; whether the signed-in user's Telegram account is
linked, not linked or blocked; the number of open questions; and counts of the
user's persistent agents with Chat and the user's persistent agents overall. It also receives
the selected Open or All tab. In **Settings → Chat**, it receives the Chat
group, Chat availability and the bot's configured, starting, connected or error
state. It never receives question or answer text, agent names, the bot name, the
Telegram account name or error text from those pages.

You can use another agent if it is persistent, runs Claude Code, Codex, opencode
or pi, and has the [AgentHive docs](../use/capabilities/agenthive-docs.md)
capability. It can't have **AgentHive access** or a **Kubernetes sandbox**: a
question must not be able to change agents or the cluster. Agents that don't
qualify are listed with the reason.

Use an agent only for this. Questions run as tasks in its workspace, next to
whatever else is in there.

## Choose the model

The helper's model decides how good and how fast the answers are. An answer must
be complete within 60 seconds, so choose a fast model that isn't busy with long
work. Questions are answered one after another.

Each question uses the helper's credential, so the provider may charge for it.
Everyone who can sign in can ask.

To see how a model does, run the
[test questions](https://github.com/vadimzharov/agenthive/blob/main/hack/ask-helper-questions.mjs)
against your install.

## What others can see

Users can ask the helper, but they don't get access to the agent.
**Questions aren't private:** the helper's owner and the admins can read questions
and answers in the agent. [Security](../reference/security.md#helper-questions) lists
what is sent.

## Stop, replace or turn off

- **Stop the agent** for a pause. Users see that the helper isn't running and get
  a link to the documentation.
- **Select another agent** to replace it. The old one stays a normal agent that
  you can delete.
- **Turn off** and save to remove Ask helper for all users.

If the selected agent no longer qualifies, for example because someone added
**AgentHive access**, it stops answering, and **Settings → Ask helper** shows why.
