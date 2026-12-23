# Use AgentHive

This section is for people who create and work with agents in the
AgentHive web UI. It starts with what to set up before your first agent,
then points to the guides for creating an agent and working with it. New
to AgentHive? [Get started](../get-started/install.md) walks you from install
to a first agent and task in one sitting.

## Before you create an agent

A new agent starts with nothing of yours: no access to your repositories,
no keys, no logins. Everything it needs comes from things you set up in
AgentHive beforehand and then pick in the create dialog. You set each one
up once, on its own page, and can attach it to as many agents as you like.
For example, one SSH key and one repository entry can serve every agent
that works on that repository.

The usual setup, in the order you'll need it:

### 1. The repositories the agent works on

On the **Repositories** page, add each repository with its SSH URL, a
display name and a default branch. When you create an agent, pick
repositories from this list and AgentHive clones them into the agent's
workspace before it starts.

AgentHive clones over **SSH only**: use a URL like
`git@github.com:org/repo.git` or `ssh://git@host:22/org/repo.git`. HTTPS
URLs aren't supported, so the agent needs an SSH key the git host accepts
(next step).

### 2. An SSH key for those repositories

To let an agent clone and push to a private repository, create an **SSH
deploy key** credential on the **Credentials** page, and add the matching
public key to the repository on your git host (with write access if the
agent should push).

### 3. A way for the agent to reach its model

The simplest way is to sign in just as you would on your own machine:
create the agent, open its terminal, and log in to Claude Code, Codex or pi
with your subscription. To avoid logging in again for every new agent, save that
login as a saved config (see below). Nothing needs to be set up
beforehand for this.

If your team runs its own **LLM gateway** (LiteLLM or another OpenAI- or
Anthropic-compatible proxy), the agent instead needs the gateway's key.
On the **Credentials** page, create an **environment** credential (a set
of environment variables) holding it:

- **Claude Code**: `ANTHROPIC_API_KEY`.
- **Codex CLI** and **opencode**: `LLM_API_KEY`.

An admin can save the gateway itself under **Settings → Agent defaults → LLM gateway
endpoints**, so the create dialog fills in its URL and models. The same
kind of credential also works for a provider API key used directly
(`ANTHROPIC_API_KEY` for Claude Code, `CODEX_API_KEY` for Codex).

An environment credential can hold other variables the agent should see,
such as `GH_TOKEN` for the GitHub CLI. Values are write-only: after you
save a credential, AgentHive never shows its values again, only the
variable names.

### 4. Optional extras

- **Saved configs**: once an agent is set up the way you like it (and, for
  Claude Code, Codex and pi, signed in), click **Save config** on that running
  agent. New agents of the same type can then start from it, with **Start
  from a saved config** in the create dialog. The **Saved configs** page
  lists them. For opencode, only the config files are saved, not the
  login.
- **Registry login**: a **registry** credential lets an agent with the
  Docker build capability push images to your registry.
- **Tool configuration files**: a **file** credential makes a small config
  file, such as a kubeconfig, available to tools inside the agent.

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

### Start from a built-in template

To start quickly, choose **From template** instead of **Blank** and pick one of the four built-in templates: **Developer** (an opencode agent for a repository), **Orchestrator** (a Claude Code agent that creates child agents), **K8s triage** (a read-only Kubernetes investigation task), or **AgentHive helper** (an agent that answers questions from this install's documentation). Fill in the open fields the template asks for and click **Create**. See [Templates](templates.md#built-in-templates) for details.

## Work with your agents

- [Agents and the Hive view](agents.md): the list of your agents, what
  each phase means, stopping and starting, and updates.
- [Work with an agent](agent-page.md): an agent's page, with its terminal,
  shell, browser and Status tab.
- [External URLs](external-urls.md): reach an agent's terminal, web UI,
  IDE or browser from outside the dashboard.

## Automate the work

- [Tasks](tasks.md): one-shot task agents, and tasks you queue on a
  persistent agent.
- [Webhooks](webhooks.md): let GitHub, GitLab, an alert or a script start
  the work.
- [API keys](api-keys.md): let a script, the command line or a coding agent
  on your computer use AgentHive as you.
- [Use from a local coding agent](local-coding-agent.md): drive AgentHive
  from a coding agent on your own machine, with a personal API key.

## Learn more

- [Credentials, repositories and saved configs](credentials.md): the
  things you attach to agents.
- [Capabilities](capabilities/index.md): what each capability does, how to
  configure it, and its prerequisites.
- [Examples](../examples/index.md): complete setups to copy, such as one
  agent that delegates issues to others.

## Find your way around

- **The sidebar** lists every page, and each of your running agents under
  **Agents**, so one click takes you to an agent's terminal. On a desktop
  you can collapse it for more room.
- **Every page and every agent tab has its own address**, so you can
  bookmark an agent's terminal or reload any page and land in the same
  place, and the browser's Back button works as you'd expect.
- **Documentation**, near the bottom of the sidebar, opens this site.
  Below it is the AgentHive version you're running.

Admins also see the **Harness**, **Images**, and **Settings** pages; see
[The Harness page](../admin/harness-page.md), [Images](../admin/images.md),
and [Settings](../admin/settings.md).

Unfamiliar term? See the [Glossary](../reference/glossary.md).
