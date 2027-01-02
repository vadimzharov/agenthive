# AgentHive

**Run Claude Code, Codex CLI, pi, opencode or any other coding agent on your own
Kubernetes cluster, each in its own sandbox, all from one web UI.**

It feels like running agents in your laptop's terminal, except that they keep
working when you close the lid, can't touch anything you didn't give them, and
have a real cluster to build, deploy and show their work on.

![AgentHive agents table](docs/images/agents.png)

- **[Works like your own terminal](#works-like-your-own-terminal)**: the same
  agent CLIs, in a browser tab. Drop in files, paste screenshots.
- **[From an idea to a running app](#from-an-idea-to-a-running-app)**: an agent
  can build, deploy and test on the cluster, and put the result on a URL.
- **[One agent plans, others do the work](#one-agent-plans-others-do-the-work)**:
  run many agents side by side, or let one manage the rest.
- **[Agents can do only what you allow](#agents-can-do-only-what-you-allow)**:
  each starts with no secrets and no cluster access.

## Quick start

You need Helm 3 and a Kubernetes cluster where you can create namespaces,
ClusterRoles and CustomResourceDefinitions, with a default StorageClass and
`linux/amd64` nodes. A homelab or test cluster is fine.

```sh
helm install agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  -n agenthive --create-namespace \
  --set auth.mode=local
kubectl -n agenthive rollout status deploy/agenthive

# The initial admin's password (user: admin)
kubectl -n agenthive get secret agenthive-initial-admin \
  -o jsonpath='{.data.password}' | base64 -d; echo

kubectl -n agenthive port-forward svc/agenthive 8080:80
# open http://localhost:8080 and sign in as admin
```

Next: [create your first agent](https://vadimzharov.github.io/agenthive/get-started/first-agent/) and
[hand it a task](https://vadimzharov.github.io/agenthive/get-started/first-task/).

**Prefer to let an agent do it?** Point Claude Code or Codex at
[`agentic-install.md`](agentic-install.md): it inspects your cluster, asks a
few questions and installs the chart. [`agentic-upgrade.md`](agentic-upgrade.md)
does the same for upgrades.

**Installing it for other people?** Read the
[security model](https://vadimzharov.github.io/agenthive/concepts/security-model/) and
[Install AgentHive](https://vadimzharov.github.io/agenthive/admin/install/) first.

## Works like your own terminal

Open an agent and you're in its real terminal interface: the same Claude Code,
Codex, pi or opencode you'd run locally, with the same commands and shortcuts.

- **Show it a screenshot.** Paste an image or drop files onto the terminal.
  AgentHive uploads them and types their paths at the prompt.
- **Copy, paste and click links** as usual.
- **Close the tab, or the laptop.** The session keeps running on the cluster.
  Pick it up later from any computer with a browser.
- **Open more terminals** next to the first: another copy of the agent in the
  same workspace, or a plain shell.
- **See what the agent sees.** Add a Chromium desktop that you and the agent
  share, or a code-server IDE on the same files.

![opencode running in the terminal on an agent's page](docs/images/terminal.png)

[Work with an agent](https://vadimzharov.github.io/agenthive/use/agent-page/) shows everything on the agent's page.

## From an idea to a running app

On a laptop, an agent stops at "it works on localhost". Here it already lives
on a cluster. Give it the **Kubernetes sandbox**, a namespace of its own where
it can deploy whatever it needs, and ask:

> Create a website for my photography portfolio in this repo. Deploy it to
> your sandbox, check that it works, and expose it at `photos.example.com`.

The agent writes the site, deploys it, tests the running copy, and creates the
Ingress that lets other people open it. Need a database? It deploys one next
to the app. Want a change? Ask, and it updates the running site.

More building blocks for the same loop:

- **Docker build** gives the agent a BuildKit daemon, so it can build and push
  container images.
- **Browser** lets it click through the app it just deployed.
- **Web share** gives you a link to a report, a chart or a static page, with
  nothing to deploy.

To expose an app, the cluster needs an ingress controller and a DNS name that
points to it. Images the agent builds need a registry your nodes can pull from.
The sandbox is for building and trying things: by default, it's deleted with
the agent. See the [Kubernetes sandbox](https://vadimzharov.github.io/agenthive/use/capabilities/k8s-sandbox/)
and [all capabilities](https://vadimzharov.github.io/agenthive/use/capabilities/).

## One agent plans, others do the work

**Run agents in parallel.** Each has its own workspace, credentials and
namespace, so one can fix the API while another writes frontend tests.

![Hive view of all agents](docs/images/hive.png)

**Hand off a task.** Give an agent instructions and walk away. It runs to
completion and keeps its output. Run it again later, or start it from a
[webhook](https://vadimzharov.github.io/agenthive/use/webhooks/). On a
persistent agent, a task can continue for a bounded number of rounds when a
round ends without a handoff.

**Let an agent manage other agents.** With **AgentHive access**, a Claude Code
agent can plan and review while the Codex or opencode agents it starts do the
work, each with only the access its job needs. It can manage only the agents
it created.

This is how AgentHive itself is built: an orchestrator agent picks up GitHub
issues, starts agents to plan and implement them, and reviews their pull
requests. Try it with the
[orchestrator example](https://vadimzharov.github.io/agenthive/use/orchestrator-example/).

## Agents can do only what you allow

A coding agent can do anything its environment lets it do, so AgentHive puts
the security boundary in the environment, not the model. Every agent starts
from a minimal base: the agent CLI and a small runtime, with no git, no
compilers, no Kubernetes API access and no secrets. You add the rest:

- **Tools**: pick a ready-made toolbox (Developer, Minimal or Kubernetes),
  [build your own](https://vadimzharov.github.io/agenthive/admin/images/), or use none.
- **Capabilities**: turn on a browser, an IDE, image builds or a sandbox, one
  agent at a time.
- **Credentials and repositories**: attach only the keys and tokens this agent
  needs. Their values are never shown again after you save them.

![New agent dialog, capabilities step](docs/images/new-instance-capabilities.png)

Kubernetes enforces the boundary, with no setup for each agent:

- its own namespace, with a resource quota
- a non-root pod under the `restricted` Pod Security Standard
- a default-deny policy for inbound traffic
- optional limits on outbound traffic, which is open by default, and an
  optional [egress proxy](https://vadimzharov.github.io/agenthive/admin/network/#egress-proxy)
- optional gVisor or Kata Containers, for a stronger boundary than containers

Network rules need a cluster network plugin that enforces NetworkPolicies.
The [security model](https://vadimzharov.github.io/agenthive/concepts/security-model/) has the full picture,
including what an agent can still do.

## And more

- **For teams**: [local accounts, OIDC or your SSO proxy](https://vadimzharov.github.io/agenthive/admin/sign-in/),
  with per-user agents, quotas, shared credentials and optional network
  isolation between users.
- **Reusable setups**: start agents from [templates](https://vadimzharov.github.io/agenthive/use/templates/) or
  from [saved configs](https://vadimzharov.github.io/agenthive/use/credentials/#saved-configs) that are already
  signed in to Claude Code or Codex.
- **Any model, any agent**: use your subscription, or an OpenAI- or
  Anthropic-compatible gateway such as LiteLLM.
  [Add other agent CLIs](https://vadimzharov.github.io/agenthive/admin/create-your-own-agent/) without changing
  AgentHive's code.
- **Automation**: a [REST API](https://vadimzharov.github.io/agenthive/api/), the [`ah` CLI](https://vadimzharov.github.io/agenthive/reference/cli/),
  and a [skill for the coding agent on your laptop](https://vadimzharov.github.io/agenthive/use/local-coding-agent/).
- **Answer agents from anywhere**: with [Chat](https://vadimzharov.github.io/agenthive/use/chat/), an agent asks you a
  question from its terminal session. You answer in AgentHive or in
  [Telegram](https://vadimzharov.github.io/agenthive/use/chat-telegram/), and it continues, even a day later.
  You can also give an agent something to do from there, without its terminal.
  With [Teams](https://vadimzharov.github.io/agenthive/use/teams/), agents can ask each other too.
- **Know what's going on**: clear reasons when an agent fails, CPU and memory
  history, and [Telegram messages](https://vadimzharov.github.io/agenthive/use/capabilities/telegram/) when an
  agent finishes or needs you.

## How it works

You describe an agent, AgentHive builds its sandbox, and you work with it from
the dashboard.

![You use AgentHive from your browser. On your Kubernetes cluster it runs each agent in its own sandbox. Other people can open an app that an agent deployed.](docs/images/how-it-works.svg)

AgentHive is a single Go binary, installed with one Helm chart and no
database. Each agent is a Kubernetes custom resource that a built-in controller
turns into a namespace and a Helm release. See [Design](https://vadimzharov.github.io/agenthive/concepts/design/).

## Documentation

Everything is at **[vadimzharov.github.io/agenthive](https://vadimzharov.github.io/agenthive/)**:
[Get started](https://vadimzharov.github.io/agenthive/get-started/install/) ·
[Use AgentHive](https://vadimzharov.github.io/agenthive/use/) ·
[Install and administer](https://vadimzharov.github.io/agenthive/admin/install/) ·
[API](https://vadimzharov.github.io/agenthive/api/)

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
