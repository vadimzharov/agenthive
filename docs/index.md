# AgentHive

**Run Claude Code, Codex CLI, pi, opencode or any other coding agent on your
own Kubernetes cluster, each in its own sandbox, all from one web UI.**

It feels like running agents in your laptop's terminal, except that they keep
working when you close the lid, can't touch anything you didn't give them, and
have a real cluster to build, deploy and show their work on.

**New here?** [Install it in 5 minutes](get-started/install.md), then
[create your first agent](get-started/first-agent.md) and
[hand it a task](get-started/first-task.md).

![You use AgentHive from your browser. On your Kubernetes cluster it runs each agent in its own sandbox. Other people can open an app that an agent deployed.](images/how-it-works.svg)

## What you can do with it {#what-its-for}

### Work with agents as if they were local

Open an agent and you're in its real terminal interface, with the commands and
shortcuts you already know. Paste a screenshot or drop files onto the terminal,
and the agent can read them. Close the tab and the session keeps running; pick
it up later from any computer with a browser. You can also open a shell, a
code editor, or a Chromium desktop that you and the agent share.

See [Work with an agent](use/agent-page.md).

![opencode running in the terminal on an agent's page](images/terminal.png)

### Go from an idea to a running app

Give an agent the [Kubernetes sandbox](use/capabilities/k8s-sandbox.md), a
namespace of its own, and it can deploy what it writes, test the running copy
and put it on a URL for other people to open. It can also
[build container images](use/capabilities/docker-build.md),
[click through the app in a browser](use/capabilities/browser.md), or
[share a page or a file](use/capabilities/web-share.md) with nothing to deploy.

See [all capabilities](use/capabilities/index.md).

### Hand off work and come back for the result

Start a task with instructions like "update the dependencies, run the tests and
summarize what broke". The agent runs to completion on the cluster and keeps
its output. Run it again later with the same or updated instructions, or start
it from a [webhook](use/webhooks.md).

See [Tasks](use/tasks.md).

### Let one agent manage others

Run several agents in parallel, each with its own workspace and credentials.
Or let one agent do the coordinating: with
[AgentHive access](use/capabilities/agenthive-access.md), a Claude Code agent
can plan and review while the Codex or opencode agents it starts do the work.
Each gets only the access its job needs, and the planning agent can manage only
the agents it created.

This is how AgentHive itself is built. The
[orchestrator example](examples/orchestrator.md) shows a complete run.

### Give a team agents, with guardrails

Each user signs in and gets their own agents. Admins choose which tools and
capabilities users may turn on, set quotas, share credentials such as an LLM
gateway key, and can isolate users' agents from each other on the network.

See [Users and access](admin/users-and-access.md).

## Why it's safe to run

A coding agent can do anything its environment lets it do, so AgentHive puts
the security boundary in the environment, not the model.

- **Agents start with almost nothing**: no secrets and no access to the
  Kubernetes API. You add the tools, capabilities, repositories and credentials
  each one needs.
- **Kubernetes enforces the boundary**: each agent has its own namespace with a
  resource quota, runs as a non-root user, and accepts no inbound traffic by
  default, except what AgentHive allows.
- **You can make it stricter**: limit outbound traffic, which is open by
  default, or run agents under gVisor or Kata Containers for a stronger
  boundary than a container.

The network rules need a cluster network plugin that enforces them. Read the
[security model](concepts/security-model.md) before you give other people
access; it also covers what an agent can still do.

## Find your way around {#where-to-go-next}

| I want to… | Go to |
|---|---|
| Try AgentHive for the first time | [Get started](get-started/install.md) |
| Use agents every day | [Use AgentHive](use/index.md) |
| Copy a complete setup | [Examples](examples/index.md) |
| Install it for other people, or upgrade it | [Install AgentHive](admin/install.md) and [Upgrade](admin/upgrade.md) |
| Understand how it works | [Design](concepts/design.md) and [the harness](concepts/harness.md) |
| Script it | [API](api/index.md) and [the `ah` CLI](reference/cli.md) |
| Drive it from the coding agent on my laptop | [Use from a local coding agent](use/local-coding-agent.md) |
| Fix a problem | [Troubleshooting](reference/troubleshooting.md) |

This site documents the version of AgentHive that serves it.

AgentHive is licensed under the Apache License 2.0.
