# AgentHive documentation

The published site (`mkdocs.yml`) is organized by what the reader is doing,
and the folders follow its navigation: `use/` (working with agents),
`admin/` (running AgentHive), `concepts/` (how it works) and `api/` (the
REST API and its guides). Pages still at the top level are being split
into those folders. If you move or rename a published page, add its old URL
to `REDIRECTS` in `mkdocs_hooks.py` so existing links keep working, and
update any app deep links in `web/src/lib/docsLinks.js` and
`internal/instances/catalog.go`.

| Page | What's in it |
|---|---|
| [Installation](installation.md) | Install, upgrade and uninstall with Helm; Ingress vs. HTTPRoute; the default NetworkPolicy. |
| [Use AgentHive](use/index.md) | What to set up before the first agent, and a map of the UI. |
| [Agents and the Hive view](use/agents.md) | The Agents table, phases, stop/start, restarts and updates, the Hive view. |
| [Work with an agent](use/agent-page.md) | An agent's page: TTY, Bash, uploads, Browser, Status. |
| [Tasks](use/tasks.md) | Task agents and tasks queued on persistent agents. |
| [Credentials, repositories and saved configs](use/credentials.md) | The library pages users attach to agents. |
| [Users and access](admin/users-and-access.md) | Roles, owners, field gating, API keys. |
| [The Harness page](admin/harness-page.md) | Capability catalog, toolbox images, custom skills. |
| [Settings](admin/settings.md) | The fleet-wide Settings page. |
| [Create and edit an agent](use/create-edit-agent.md) | Step-by-step guide to creating and editing agents, modes, capabilities, credentials and storage. |
| [API reference](api/index.md) | Interactive route reference; API client guides are under `api/guides/`. |
| [Security notes](security.md) | What to know before exposing AgentHive: auth modes, per-component privileges, RBAC, network policies, API keys. |
| [Architecture](architecture.md) | How it works inside, design decisions, and how each feature was verified. |
| [The harness](concepts/harness.md) | How each agent's isolated environment is built, and what every agent gets by default. |
| [Agent lifecycle](concepts/agent-lifecycle.md) | How changes, updates and restarts reach a running agent. |
| [External URLs](use/external-urls.md) | Reaching an agent's terminal, web UI or browser from outside the dashboard. |
| [Storage](admin/storage.md) | Where AgentHive stores records, credentials, task data and persistent volumes; retention and backup boundaries. |
| [Development](development.md) | Running from source, repo layout, frontend stack. |
| [Known gaps](roadmap.md) | Accepted limitations and the natural next steps. |
| [Design: CRDs and a reconcile loop](design/operator.md) | Proposal (#135): move instance state to CRDs with a controller, keep Helm and no external DB. |

Also in the repo root:

- [`agentic-install.md`](../agentic-install.md) and
  [`agentic-upgrade.md`](../agentic-upgrade.md): install and upgrade guides
  written for AI coding agents.
- [`AGENTS.md`](../AGENTS.md): rules for coding agents (and humans) changing
  this repo.
- [`RELEASING.md`](../RELEASING.md): how releases are cut and published.
