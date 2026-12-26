# Ask helper

The Ask helper lets users get help about what they see on screen, without
leaving the page. An administrator chooses which agent answers the
questions, then selects it in **Settings**.

## Create the helper agent

The built-in **AgentHive helper** template is the standard way to create
one. It has the AgentHive docs capability and no AgentHive access or
Kubernetes sandbox.

1. On **Settings** navigate to **Ask helper**. When no helper is selected,
   the card offers a **Create AgentHive helper agent** button.
2. The create dialog opens with the template pre-filled. Choose the agent's
   model and credential, then create it.
3. Return to **Settings** and select the agent you just created.

You can also create the agent from the template on the **Templates** page,
then select it in **Settings**.

## Choose the helper in Settings

On **Settings** navigate to **Ask helper**. The card shows the current
selection (or a notice when no helper is configured).

To select an agent, open the drop-down and pick a persistent agent that
meets the requirements. To disable the helper, select **Turn off** and
save.

The helper's agent stays private: users can ask it questions, but they do
not get access to its page or controls.

## Choose the helper's model

The helper agent uses the model and credential configured on the agent
itself. To change the model:

1. Edit the helper agent (from the **Hive** view, or ask the helper agent's
   owner for access).
2. Change the LLM gateway endpoint or the agent image on the Agent step.
3. Save the changes.

The model affects both answer quality and speed. A faster model with
available capacity reaches the 5-second target for the first text. The
model provider charges for each question the helper answers.

## What others can read

Questions are not private. The helper's owner and administrators can read
them, because all questions run in the same agent workspace. The panel
shows this notice to users next to the **Ask** button.

Credential values, passwords, API keys, custom environment variables, task
instructions and `opencode.json` contents are never sent to the helper.
Only the labelled fields shown in **Show what is sent** are included.

## Stopping the helper

To stop the helper without deleting the agent, stop the agent from the
**Hive** view or the agent page. While stopped, the panel shows that the
helper is not running and links to the documentation for the current page.

When you restart the agent, the helper becomes available again.

## Replacing the helper

To replace the helper with a different agent:

1. Create the replacement agent (from the template or by editing an
   existing one).
2. On **Settings** navigate to **Ask helper** and select the new agent.
3. The old helper agent becomes a normal agent again. You can delete it
   or repurpose it.

## Why an agent can't be the helper

An agent is refused as a helper when it:

- is a task agent (not persistent);
- is not a built-in agent type (Claude Code, Codex, opencode, or pi);
- does not have the AgentHive docs capability;
- has AgentHive access enabled;
- has the Kubernetes sandbox enabled.

Those limits prevent a question from asking the helper to change other
agents or the cluster. If a selected agent becomes ineligible after
selection, the Settings card shows its name and the reason it can no
longer be used.

## Limits

- One waiting or running question per user at a time.
- The queue holds 10 tasks. When it is full, new questions are rejected
  with a message that the queue is full.
- Each question has a 60-second limit.
- The agent keeps its 20 newest tasks. Older conversations cannot be
  continued.
