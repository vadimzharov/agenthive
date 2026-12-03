# AgentHive

**Run Claude Code, Codex CLI and opencode on your own Kubernetes cluster —
each agent in its own sandbox, all of them from one web UI.**

Spin up as many coding agents as you need, give each one only the repos,
credentials and tools it should have, and work with them from your browser:
their terminal, an IDE, even a Chromium desktop the agent can drive. Or skip
the chat entirely: hand an agent a task, let it run, and read the result.

![AgentHive agents table](docs/images/agents.png)

## Why AgentHive

### A real sandbox for every agent

A coding agent can do anything its environment lets it do, so AgentHive
makes the environment the boundary. Every agent gets its own Kubernetes
namespace with a resource quota, a default-deny network policy and Pod
Security enforcement, and runs unprivileged. Add gVisor or Kata for a
stronger boundary. One agent going wrong can't touch another.

### Everything in the browser

Open any agent's terminal, a shell in its pod, a code-server IDE, or a
Chromium desktop the agent drives, embedded right in the dashboard. Every
page and tab has its own URL, so you can bookmark and share them. No
`kubectl`, no SSH, nothing to install on your laptop.

| | |
|---|---|
| ![Embedded Claude Code terminal](docs/images/terminal.png) | ![Hive view of all agents](docs/images/hive.png) |

### Interactive agents or one-shot tasks

Keep an agent running and come back to it whenever you like, or give it
instructions and walk away. Tasks run to completion, keep their output, and
can be re-run with the same or updated instructions. Persistent agents
can queue tasks too, alongside your interactive session.

![Task output](docs/images/tasks-06a-finished-output.png)

### You decide what each agent can do

Agents start from a minimal base and get only what you switch on:

- **Toolbox**: git, kubectl, helm, compilers, or your own tools image.
- **Capabilities**: build and push images, a sandbox namespace to deploy
  into, Kubernetes awareness, a browser, custom skills.
- **Credentials**: SSH deploy keys, API tokens and registry logins, stored
  once and attached where needed. Values are never shown again.
- **LLM gateways**: point agents at LiteLLM or any OpenAI- or
  Anthropic-compatible proxy, configured in one place.
- **Repositories**: cloned into the workspace when the agent starts.

![New agent dialog](docs/images/new-instance.png)

### Also

- **For teams**: local accounts or your SSO proxy, admin and user roles,
  per-user agents, sharing of credentials and repositories, and optional
  network isolation between users.
- **Tells you what's wrong**: a failing agent shows why (a crash loop, an
  image that won't pull, git's clone error), with pod events and logs in
  its Status tab.
- **Saved configs**: start new agents from a saved setup, including Claude
  Code and Codex logins and session history.
- **Simple to run**: one Helm chart, no database. Everything is also
  available through a REST API.

## Quick start

You need a Kubernetes cluster where you can create namespaces and
ClusterRoles, and Helm 3.

```sh
helm install agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  --version <x.y.z> -n agenthive --create-namespace \
  --set auth.mode=none

kubectl -n agenthive port-forward svc/agenthive 8080:80
# open http://localhost:8080
```

Add a credential on the **Credentials** page (for example an env bundle
with `ANTHROPIC_API_KEY`), then click **New instance**.

> [!WARNING]
> With `auth.mode=none`, anyone who can reach AgentHive is an admin. Keep it
> behind port-forward or a VPN, or switch to `auth.mode=local` or
> `auth.mode=proxy` before exposing it. See [Installation](docs/installation.md)
> and [Security](docs/security.md).

Prefer to let an agent do it? Point Claude Code or Codex at
[`agentic-install.md`](agentic-install.md): it inspects your cluster, asks a
few questions and installs the chart. [`agentic-upgrade.md`](agentic-upgrade.md)
does the same for upgrades.

## How it works

1. **You describe an agent**: which CLI, which repos, which credentials
   and which capabilities.
2. **AgentHive builds its sandbox**: a fresh namespace with guardrails, a
   pod running the agent with the tools you chose, and only the secrets you
   attached.
3. **You work with it**: open its terminal, IDE or browser from the
   dashboard, or give it a task and read the result.

```mermaid
flowchart LR
    you([You]) -->|web UI or REST API| ah[AgentHive]
    ah -->|builds and manages| sb1
    ah -->|builds and manages| sb2
    subgraph sb1 ["Sandbox: my-claude"]
        direction TB
        a1["Claude Code<br/>+ toolbox<br/>+ capabilities"]
        g1["quota · network policy<br/>attached secrets · volumes"]
    end
    subgraph sb2 ["Sandbox: nightly-task"]
        direction TB
        a2["Codex CLI<br/>runs a task, keeps the output"]
        g2["quota · network policy<br/>attached secrets · volumes"]
    end
```

Under the hood, AgentHive is a single Go binary. Each agent is a Kubernetes
custom resource that a built-in controller turns into a namespace and a
Helm release. Details: [Architecture](docs/architecture.md).

## Documentation

**[AgentHive docs](https://vadimzharov.github.io/agenthive/)**: start with
[installation](docs/installation.md), then
[create your first agent](docs/create-edit-agent.md) and take the
[UI tour](docs/ui-guide.md). Before exposing AgentHive to others, read the
[security notes](docs/security.md). Scripting it? See the
[REST API](docs/api/).

What's new in each version, with upgrade notes:
[GitHub Releases](https://github.com/vadimzharov/agenthive/releases).

Contributing (humans and agents): [`AGENTS.md`](AGENTS.md). Releases:
[`RELEASING.md`](RELEASING.md).
