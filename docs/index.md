# AgentHive

AgentHive runs coding agents (Claude Code, Codex CLI and opencode) on your
own Kubernetes cluster, each one in its own sandbox, and lets you manage
and use all of them from one web UI.

You create an agent in a few clicks: pick the agent, the repositories it
works on, the credentials it may use and the tools it gets. AgentHive builds
it an isolated environment and gives you its terminal, an IDE and a browser
right in the dashboard. You can keep an agent running and come back to it,
or hand it a task and read the result when it's done.

![AgentHive agents table](images/agents.png)

## What it's for

**Run several agents in parallel without them stepping on each other.**
One Claude Code agent fixes a bug in the API repo while a Codex agent writes
tests for the frontend. Each has its own workspace, its own credentials and
its own namespace, and you switch between their terminals from one page,
on any computer with a browser.

**Hand off work and come back for the result.** Start a task with
instructions like "update the dependencies, run the tests and summarize what
broke". The agent runs to completion on the cluster, not on your laptop, and
keeps its output. Run it again later with the same or updated instructions.

**Let an agent build, deploy and test, safely.** Give an agent a BuildKit
daemon, a private registry and a sandbox namespace. It can build an image,
push it, deploy it into its sandbox and check that it works, without any
access to the rest of the cluster.

**Give a team agents, with guardrails.** Each user signs in and gets their
own agents. Admins choose the toolbox images and decide which capabilities
users may turn on, can share credentials such as an LLM gateway key with
everyone, and can keep users' agents isolated from each other on the
network.

## Why it's safe to run

Every agent starts from a minimal base with no access to the Kubernetes API
and no secrets, and gets only the tools, capabilities, repositories and
credentials you give it. Its namespace has Pod Security at `restricted`, a
default-deny NetworkPolicy, and a resource quota. See
[The harness](concepts/harness.md) for the full picture.

## Where to go next

- **New to AgentHive?** Read [Use AgentHive](use/index.md): what to set up
  before your first agent, and where everything is in the UI.
- **Installing it?** Start with [Installation](installation.md), and read
  the [security notes](security.md) before exposing it to anyone else.
- **Curious how it works?** [The harness](concepts/harness.md) and
  [Agent lifecycle](concepts/agent-lifecycle.md) explain the model.
- **Scripting it?** The [API section](api/index.md) has guides and an
  interactive reference.

This site documents the version of AgentHive that serves it.
