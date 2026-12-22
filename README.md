# AgentHive

**Run Claude Code, Codex CLI, pi, opencode or any other coding agent on your own
Kubernetes cluster — each agent in its own sandbox, all from one web UI.**

Spin up as many coding agents as you need. Each one starts from a minimal
base with no cluster access and no secrets, and gets only the tools,
capabilities, repos and credentials you give it. Work with them from your
browser: their terminal, an IDE, even a Chromium desktop the agent can drive. Or skip
the chat entirely: hand an agent a task, let it run, and read the result.

![AgentHive agents table](docs/images/agents.png)

## Why AgentHive

### An agent can do only what you allow

A coding agent can do anything its environment lets it do, so AgentHive
puts the security boundary in the environment, not the model. It doesn't
hand every agent one big image with every tool in it. Each agent starts
from a minimal base: the agent CLI in its unmodified vendor image, plus a
small runtime that serves its terminal. The base has no git, no kubectl,
no compilers, no access to the Kubernetes API and no secrets. On top of it,
you choose what each agent gets:

1. **Tools**: the toolbox decides which binaries the agent can run. It's on
   by default, because almost every agent needs tools. Choose Developer for
   general development, Minimal for light editing, or Kubernetes for cluster
   debugging. Turn it off for an agent that should only chat and edit files. You can also build
   your own toolbox image that contains exactly the tools you want to give
   agents. It holds only tools, not an agent, so you don't rebuild any
   agent image, and the same toolbox works with built-in and custom agent
   definitions. Build it on the Images page, add it to the Harness toolbox
   catalog and pick it for each agent.
2. **Custom agents**: add coding-agent CLIs by creating an AgentDefinition,
   without changing AgentHive code.
3. **Capabilities**: safely give the agent more to work with, one piece at
   a time. Some run inside the agent's pod, such as a Chromium browser
   the agent can drive, a code-server IDE, or a web share where the agent
   publishes pages and files for you to open or download. Others run as separate
   services next to the agent, each in its own namespace: a BuildKit
   daemon to build container images, a private registry to push them to,
   or a sandbox namespace where the agent has admin rights to deploy and
   test what it built. A capability's namespace gets its own quota and a
   default-deny NetworkPolicy, and only that agent can reach the service.
   The sandbox is the only place the agent can touch the Kubernetes API.
   Capabilities are opt-in for each agent and shown on its page, and
   AgentHive rejects combinations that don't make sense.
4. **Credentials and repositories**: attach only the SSH keys, tokens and
   registry logins an agent needs. Credential values are write-only and
   never shown again.

![New agent dialog, capabilities step](docs/images/new-instance-capabilities.png)

### Kubernetes guardrails, on by default

Every agent gets the guardrails Kubernetes offers, without any setup:

- **Its own namespace**, plus a separate namespace for each capability
  that runs its own workloads. One agent can't touch another.
- **Pod Security Admission at `restricted`**: non-root, no privilege
  escalation, all Linux capabilities dropped, seccomp `RuntimeDefault`.
- **No Kubernetes API access**: no service account token, unless a
  capability needs cluster access, and then only to its own sandbox
  namespace.
- **A default-deny NetworkPolicy** for inbound traffic, with an optional
  mode that also isolates different users' agents from each other.
- **A ResourceQuota and LimitRange**, so one agent can't use up the
  cluster.
- **Optional gVisor or Kata** through a RuntimeClass, when you want a
  stronger boundary than containers.

Outbound traffic is open by default so agents can reach their LLM and git
hosts. The **Agent egress** switch on the **Network** page can restrict
outbound traffic with egress presets. Use a CNI that enforces
NetworkPolicies. The [security model](https://vadimzharov.github.io/agenthive/concepts/security-model/) covers these points
and the rest of the threat model.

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

### Also

- **Agent metrics**: optional seven-day per-agent CPU and memory history from metrics-server.
- **LLM gateways**: point agents at LiteLLM or any OpenAI- or
  Anthropic-compatible proxy, configured in one place.
- **For teams**: local accounts, built-in OIDC sign-in, or your SSO proxy, admin
  and user roles,
  per-user agents, per-user agent quotas, sharing of credentials and
  repositories, and optional network isolation between users.
- **Tells you what's wrong**: a failing agent shows why (a crash loop, an
  image that won't pull, git's clone error), with pod events and logs in
  its Status tab.
- **Saved configs**: start new agents from a saved setup, including Claude
  Code and Codex logins and session history.
- **Templates**: start from a built-in one (developer, orchestrator, Kubernetes
  triage, AgentHive helper) or save your own setup, and fill in only the
  fields the template leaves open.
- **AgentHive access**: let an agent create task or persistent child agents,
  follow their work, and clean them up. Children are linked to the parent,
  limited per parent, and deleted with it.
- **Local coding agent skill**: drive AgentHive from a coding agent on your
  own machine with a personal API key. See the
  [local coding agent guide](https://vadimzharov.github.io/agenthive/use/local-coding-agent/).
- **`ah` CLI**: a convenience client for the AgentHive API, available in
  agent pods and downloadable for local use. See the
  [CLI reference](https://vadimzharov.github.io/agenthive/reference/cli/).
- **Node scheduling**: let admins allow users to place each agent on a
  dedicated node pool using node labels and tolerations.
- **Telegram notifications**: let an agent send messages and files to a
  Telegram chat when a task finishes or it needs a human decision.
- **Simple to run**: one Helm chart, no database. Everything is also
  available through a REST API.

## Quick start

You need a Kubernetes cluster where you can create namespaces and
ClusterRoles, and Helm 3.

```sh
helm install agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  -n agenthive --create-namespace \
  --set auth.mode=local

# The initial admin's password (user: admin)
kubectl -n agenthive get secret agenthive-initial-admin \
  -o jsonpath='{.data.password}' | base64 -d; echo

kubectl -n agenthive port-forward svc/agenthive 8080:80
# open http://localhost:8080 and sign in as admin
```

[Get started](https://vadimzharov.github.io/agenthive/get-started/install/) continues from here: adding a
user, your first agent and your first task. Before anyone else uses it, read
the [security model](https://vadimzharov.github.io/agenthive/concepts/security-model/) and
[Install AgentHive](https://vadimzharov.github.io/agenthive/admin/install/) for a shared install.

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
Helm release. Details: [Design](https://vadimzharov.github.io/agenthive/concepts/design/).

## Documentation

**[AgentHive documentation](https://vadimzharov.github.io/agenthive/)**. New here? [Get started](https://vadimzharov.github.io/agenthive/get-started/install/):
install AgentHive in five minutes, create your first agent and hand it a
task. Then [Use AgentHive](https://vadimzharov.github.io/agenthive/use/) covers everything in the web UI, and
[Install AgentHive](https://vadimzharov.github.io/agenthive/admin/install/) a shared install. Before exposing
AgentHive to others, read the [security model](https://vadimzharov.github.io/agenthive/concepts/security-model/).
Scripting it? See the [REST API](https://vadimzharov.github.io/agenthive/api/).

What's new in each version, with upgrade notes:
[GitHub Releases](https://github.com/vadimzharov/agenthive/releases).

## Contributing

See [`CONTRIBUTING.md`](CONTRIBUTING.md) for how to report bugs, request
features and submit pull requests. Agents (and humans) working on the
code follow [`AGENTS.md`](AGENTS.md); releases follow
[`RELEASING.md`](RELEASING.md).

## License

Licensed under the Apache License 2.0 -- see
[`LICENSE`](LICENSE) for details.
