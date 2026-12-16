# AgentHive

AgentHive runs coding agents on your own Kubernetes cluster, each one in its
own sandbox, and lets you manage them from one web UI. It includes built-in
definitions for Claude Code, Codex CLI and opencode; administrators can add
other agent CLIs without changing AgentHive code.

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

**Let one agent plan the work and others do it.** Use Claude Code to plan
and review, and hand the work itself to Codex or opencode agents running
cheaper models, each in its own secure environment: a child agent gets
only the tools, capabilities and credentials its job needs, which can be
far less than the planning agent has. With the **AgentHive access** capability, an agent can
create task or persistent child agents, give them instructions, follow their
progress, read their results and clean them up. Children belong to the same owner,
get only what the parent attaches, can't create children of their own, and
are deleted with their parent. This is how AgentHive itself is
built: a Claude Code agent picks up a GitHub issue and starts an opencode
agent to write a plan, then reviews the plan in the issue thread until it's
right. Next it starts another agent to implement the plan, test it on a
test cluster and open a pull request, and reviews that until it's ready to
merge. The orchestrating agent can manage only the agents it created, they
can't start agents of their own, and deleting it deletes them too.
API clients can follow the [child delegation guide](api/guides/delegating-to-child-agents.md)
for task handoffs, bounded waits, and run retention.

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
default-deny NetworkPolicy, and a resource quota. For a stronger boundary
than a container, an agent can run under **gVisor** or **Kata
Containers** when your cluster has a RuntimeClass for them: its pod then
runs on a sandboxed kernel or in a lightweight VM. The Docker build
capability can run its BuildKit daemon in a Kata VM too. See
the [security model](concepts/security-model.md) for the full picture,
including what an agent can still do.

## Where to go next

- **Trying it for the first time?** [Get started](get-started/install.md):
  install it in five minutes, create your first agent, and hand it a task.
- **Setting up for real work?** Read [Use AgentHive](use/index.md): what to
  set up before your first agent, and where everything is in the UI.
- **Installing it?** Start with [Install AgentHive](admin/install.md), and
  read the [security model](concepts/security-model.md) before exposing it
  to anyone else.
- **Curious how it works?** [Design](concepts/design.md) gives the overview;
  [the harness](concepts/harness.md) and [Agent lifecycle](concepts/agent-lifecycle.md)
  explain the environment and how changes reach it.
- **Scripting it?** The [API section](api/index.md) has guides and an
  interactive reference. You can also drive AgentHive from a coding agent on
  your own machine: see the [local coding agent guide](use/local-coding-agent.md).

This site documents the version of AgentHive that serves it.

AgentHive is licensed under the Apache License 2.0.
