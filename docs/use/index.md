# Use AgentHive

This section is for people who create and work with agents in the
AgentHive web UI. It starts with what to set up before your first agent,
then points to the guides for creating an agent and working with it, and
ends with a short map of the UI.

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
create the agent, open its terminal, and log in to Claude Code or Codex
with your subscription. To avoid logging in again for every new agent, save that
login as a saved config (see below). Nothing needs to be set up
beforehand for this.

If your team runs its own **LLM gateway** (LiteLLM or another OpenAI- or
Anthropic-compatible proxy), the agent instead needs the gateway's key.
On the **Credentials** page, create an **environment** credential (a set
of environment variables) holding it:

- **Claude Code**: `ANTHROPIC_API_KEY`.
- **Codex CLI** and **opencode**: `LLM_API_KEY`.

An admin can save the gateway itself under **Settings → LLM gateway
endpoints**, so the create dialog fills in its URL and models. The same
kind of credential also works for a provider API key used directly
(`ANTHROPIC_API_KEY` for Claude Code, `CODEX_API_KEY` for Codex).

An environment credential can hold other variables the agent should see,
such as `GH_TOKEN` for the GitHub CLI. Values are write-only: after you
save a credential, AgentHive never shows its values again, only the
variable names.

### 4. Optional extras

- **Saved configs**: once an agent is set up the way you like it (and, for
  Claude Code and Codex, signed in), click **Save config** on that running
  agent. New agents of the same type can then start from it, with **Start
  from a saved config** in the create dialog. The **Saved configs** page
  lists them. For opencode, only the config files are saved, not the
  login.
- **Registry login**: a **registry** credential lets an agent with the
  Docker build capability push images to your registry.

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

- [Agents and the Hive view](agents.md): the list of your agents, what
  each phase means, stopping and starting, and updates.
- [Work with an agent](agent-page.md): an agent's page, with its terminal,
  shell, browser and Status tab.
- [Tasks](tasks.md): one-shot task agents, and tasks you queue on a
  persistent agent.
- [Credentials, repositories and saved configs](credentials.md): the
  things you attach to agents.
- [External URLs](external-urls.md): reach an agent's terminal, web UI,
  IDE or browser from outside the dashboard.

## Find your way around

The sidebar lists every page, plus each running agent under **Agents** for
one-click access to its terminal. Just above the version label,
**Documentation** and **API reference** open this site and the API
reference in a new tab. The login page also has a Documentation link for
users who are not signed in.

The bottom of the sidebar shows the running AgentHive version, the same
value as `GET /api/version`: a release tag such as `v1.2.0`, which links to
its GitHub release notes, or `sha-<shortsha>` for a dev build. On desktop,
**Collapse sidebar** beside the AgentHive title gives the page more room,
and **Expand sidebar** brings it back. The choice is saved in this browser
and doesn't change the mobile navigation drawer.

Admins also see the **Harness** and **Settings** pages; see
[The Harness page](../admin/harness-page.md) and
[Settings](../admin/settings.md).

### Page URLs {#path-urls}

Every page and agent tab has its own URL, so the browser's Back and Forward
buttons work, and you can bookmark or share a link to any of them.

| Page / tab | URL pattern |
|---|---|
| Agents list | `/agents` |
| Agent page (default tab) | `/agents/<id>` |
| Agent terminal | `/agents/<id>/terminal` |
| Agent shell (Bash) | `/agents/<id>/shell` |
| Agent browser | `/agents/<id>/browser` |
| Agent status | `/agents/<id>/status` |
| Agent output (task) | `/agents/<id>/output` |
| Settings | `/settings` |
| Harness | `/harness` |
| Credentials | `/credentials` |
| Repositories | `/repositories` |
| Saved configs | `/saved-configs` |
| Saved config files | `/saved-configs/<id>/files` |
| API keys (local and proxy auth modes) | `/api-keys` |

`/` opens `/agents`, and so does any unknown path. An unknown agent ID also
opens `/agents`, with "Agent not found". An unknown tab opens the agent's
default tab: Terminal for persistent agents, Output for tasks. A task that
finishes while you're on its TTY, Bash or Browser tab switches to Output;
its Status tab stays available.

The screenshots in these pages come from a demo install with throwaway data
(`example.com` hostnames, fake credentials).
