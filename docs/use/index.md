# Use AgentHive

This section is for people who create and work with agents in the
AgentHive web UI. It starts with what to set up before your first agent,
then points to the guides for creating an agent and working with it.

## Before you create an agent

An agent only gets what you attach to it, so set these up first. Each one
is created once and can then be attached to any number of agents.

### 1. A credential for your LLM

The agent needs a key for the model it talks to. On the **Credentials**
page, create an **environment** credential (a set of environment
variables) with the key in it:

- **Claude Code**: `ANTHROPIC_API_KEY`.
- **Codex CLI** and **opencode** through an LLM gateway: `LLM_API_KEY`.
- **Codex CLI** with an OpenAI key directly: `CODEX_API_KEY`.

The same environment credential can hold other variables the agent should
see, such as `GH_TOKEN` for the GitHub CLI. Values are write-only: after
you save a credential, AgentHive never shows its values again, only the
variable names.

If you don't have a key to store, you can also sign in to Claude Code or
Codex from the agent's terminal after creating it, and keep that login in a
saved config (see below).

### 2. An SSH key for private repositories

To let an agent clone and push to a private repository, create an **SSH
deploy key** credential on the **Credentials** page, and add the matching
public key to the repository on your git host (with write access if the
agent should push).

### 3. The repositories the agent works on

On the **Repositories** page, add each repository with its SSH URL, a
display name and a default branch. When you create an agent, pick
repositories from this list and AgentHive clones them into the agent's
workspace before it starts.

### 4. Optional extras

- **Registry login**: a **registry** credential lets an agent with the
  BuildKit capability push images to your registry.
- **LLM gateway**: if your team uses LiteLLM or another OpenAI- or
  Anthropic-compatible proxy, an admin can save it under **Settings → LLM
  gateway endpoints**, and the create dialog fills in its URL and models.
- **Saved configs**: once an agent is set up the way you like it (and, for
  Claude Code and Codex, signed in), click **Save config** on that running
  agent. New persistent agents of the same type can then start from it,
  with **Start from a saved config** in the create dialog. The **Saved
  configs** page lists them. For opencode, only the config files are saved,
  not the login.

In multi-user installs, credentials, repositories and saved configs are
personal by default. Credentials and repositories can be shared with
everyone; sharing a credential lets others use its value in their agents.

## Create an agent

Click **New instance** on the **Agents** page. The dialog walks you through
the agent type and mode, repositories, capabilities, skills and
credentials, and shows a review before it creates anything.
[Create and edit an agent](create-edit-agent.md) explains every option.

Choose the mode first:

- **Persistent**: the agent keeps running, with its own terminal and URLs,
  until you stop or delete it.
- **Task**: you give it instructions, it runs to completion, and you read
  the output.

## Work with your agents

The [UI guide](../ui-guide.md) covers the rest of the UI:

- the **Agents** table and the Hive view of all your agents;
- an agent's page, with its terminal, shell, IDE, browser and Status tab;
- tasks on persistent agents, and task output;
- the **Credentials**, **Repositories**, **Saved configs** and
  **Settings** pages.

To reach an agent's terminal, web UI or browser from outside the dashboard,
see [External URLs](external-urls.md).
