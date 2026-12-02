# AgentHive

**Run coding agents on your own Kubernetes cluster, each in its own sandbox,
from one web UI.**

AgentHive is a control plane for [opencode](https://opencode.ai), Claude Code
and [Codex CLI](https://developers.openai.com/codex). Every agent you create
gets its own namespace (`hive-<id>`, never named after the agent), its own
Helm release, its own volumes and its own network policy. You manage all of them from an admin UI or a REST API, and
open each agent's terminal, shell, IDE or browser right in the dashboard.

![AgentHive agents table](docs/images/agents.png)

## Features

- **Three agents, one workflow.** opencode (with its web UI), Claude Code and
  Codex CLI (in a ttyd terminal), all created and configured the same way.
- **Isolation per instance.** A namespace each, with a ResourceQuota,
  LimitRange, default-deny ingress NetworkPolicy and Pod Security
  enforcement. Optional gVisor/Kata via RuntimeClass.
- **Persistent agents or one-shot tasks.** Keep an agent running with its own
  URL, or hand it an instruction, let it run to completion, and read the
  output. Re-run a finished task with the same or updated instructions.
- **Everything in the browser.** The agent's terminal, a shell, a
  code-server IDE and a Chromium desktop the agent can drive, all embedded in
  the dashboard. Headless browser option for agents that only need CDP.
- **Shareable URLs.** Every page and agent tab has a unique path URL.
  Deep links, bookmarks, and browser Back/Forward all work correctly.
- **Capabilities you switch on per instance.** buildkitd and a private
  registry for building images, an admin sandbox namespace for deploying to
  a real cluster, Kubernetes-awareness, custom skills.
- **Credentials library.** Store SSH deploy keys, API tokens and registry
  logins once, attach them to any instance. Values are never shown again.
- **LLM gateways.** Point agents at LiteLLM or any OpenAI/Anthropic-compatible
  proxy, configured centrally.
- **Saved configs.** Keep agent configuration and, for Claude Code and Codex,
  login and session history to start new instances from. OpenCode saves
  provider configuration files only.
- **Repositories.** Clone SSH repositories into the workspace at creation.
- **Multi-user support.** Three auth modes (`none`, `local`, `proxy`) with role-based access, instance ownership, credential/repository sharing, field gating for non-admins, and optional network isolation between users' agents.
- **Says what's wrong.** A Degraded or failed agent shows the reason inline
  (a crash loop, an image that can't be pulled, git's error for a clone),
  and its Status tab shows the pod, containers, volumes, recent events and
  a crashing container's last log lines. No `kubectl` needed.
- **No database.** Each instance is an `AgentInstance` custom resource,
  applied by a built-in controller that survives restarts mid-change and
  shows each change's progress. `helm install` it and you're done.

| | |
|---|---|
| ![Embedded Claude Code terminal](docs/images/terminal.png) | ![New instance dialog](docs/images/new-instance.png) |
| ![Hive view](docs/images/hive.png) | ![Harness page](docs/images/harness.png) |

More in the [UI guide](docs/ui-guide.md) and [create/edit-agent guide](docs/create-edit-agent.md).

## Quick start

You need a Kubernetes cluster where you can create namespaces and
ClusterRoles, and Helm 3. Release images are public on GHCR (`linux/amd64`).

```sh
helm install agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  --version <x.y.z> -n agenthive --create-namespace \
  --set auth.mode=none

kubectl -n agenthive port-forward svc/agenthive 8080:80
# open http://localhost:8080
```

Then add a credential (for example an env bundle with `ANTHROPIC_API_KEY`) on
the **Credentials** page and click **New instance**.

To expose the UI with an Ingress or a Gateway API HTTPRoute, see
[Installation](docs/installation.md). Or let your AI coding agent do it:
point Claude Code or Codex at [`agentic-install.md`](agentic-install.md) and
it will inspect your cluster, ask a few questions and install the chart.
To upgrade later, point it at [`agentic-upgrade.md`](agentic-upgrade.md): it
reads the release notes for every version you skip, updates your values file
with you, upgrades, and checks the result.

> [!WARNING]
> **`auth.mode=none` gives everyone full admin access.** In the default
> `auth.mode=none` mode, anyone who can reach the UI or API can create
> agents, attach credentials and open shells in agent pods. Keep it
> behind port-forward, a VPN or an authenticating proxy. For multi-user
> setups use `auth.mode=local` (built-in password accounts) or
> `auth.mode=proxy` (an authenticating proxy in front of AgentHive).
> Read the [security notes](docs/security.md) before exposing it.

## How it works

```mermaid
flowchart LR
    admin([Admin]) -->|UI / REST API| ah
    subgraph agenthive ["namespace: agenthive"]
        ah["agenthive<br/>UI + API"]
        state[("AgentInstance CRs + ConfigMaps + Secrets<br/>instances, settings, credentials")]
        ah --- state
    end
    ah -->|"client-go: namespace, quota,<br/>NetworkPolicy, Secrets"| ns1
    ah -->|"Helm SDK: install<br/>charts/agenthive-instance"| ns1
    ah --> ns2
    subgraph ns1 ["namespace: hive-k7x2mq9dbr4z (my-claude)"]
        a1["Claude Code pod<br/>+ optional sidecars"]
    end
    subgraph ns2 ["namespace: hive-p4wz8s2tcn6g (my-opencode)"]
        a2["opencode pod<br/>+ optional sidecars"]
    end
```

- **agenthive** is one Go binary that serves the React admin UI and the REST
  API, and runs the AgentInstance controller. It is deployed with
  `charts/agenthive`.
- Creating or editing an instance saves it as an `AgentInstance` resource
  (the API answers `202`, or waits with `?wait=true`). The controller creates
  the namespace and its guardrails, copies the attached credentials into
  Secrets, and installs `charts/agenthive-instance` (embedded in the binary)
  as a Helm release, recording each step and the result in the resource's
  status. `kubectl get agentinstances` lists them with their phase.
- Agent pods run the vendor images (`ghcr.io/anomalyco/opencode`,
  `node:22-alpine`). A small **agent-runtime** image supplies what every pod
  needs at startup (tini, tmux, ttyd, the agent CLIs). The **toolbox** on
  top (git, kubectl, helm, ...) is optional per instance, and can be your
  own image. Without it the agent can chat and edit files, nothing more.
- AgentHive's own state is `AgentInstance` resources, ConfigMaps and Secrets
  in its namespace, plus one PVC for saved configs.

Details: [Architecture](docs/architecture.md).

## Documentation

Public documentation: [AgentHive docs](https://vadimzharov.github.io/agenthive/).


| | |
|---|---|
| [Installation](docs/installation.md) | Helm install, Ingress or HTTPRoute, upgrade, uninstall |
| [Agent lifecycle](docs/agent-lifecycle.md) | How per-agent releases are changed, updated and restarted |
| [UI guide](docs/ui-guide.md) | Tour of the admin UI |
| [API reference](docs/api.md) | Every REST endpoint, with examples |
| [Security notes](docs/security.md) | Read before exposing AgentHive |
| [Architecture](docs/architecture.md) | Design decisions and how each feature works |
| [Development](docs/development.md) | Run from source, repo layout |
| [Known gaps](docs/roadmap.md) | Limitations and next steps |

What's new in each version, with upgrade notes:
[GitHub Releases](https://github.com/vadimzharov/agenthive/releases).

Contributing (humans and agents): [`AGENTS.md`](AGENTS.md). Releases:
[`RELEASING.md`](RELEASING.md).
