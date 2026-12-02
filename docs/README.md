# AgentHive documentation

| Page | What's in it |
|---|---|
| [Installation](installation.md) | Install, upgrade and uninstall with Helm; Ingress vs. HTTPRoute; the default NetworkPolicy. |
| [UI guide](ui-guide.md) | A tour of the admin UI with screenshots. |
| [Create and edit an agent](create-edit-agent.md) | Step-by-step guide to creating and editing agents, modes, capabilities, credentials and storage. |
| [API reference](api/reference/) | Every `/api/...` route: request and response bodies, status codes, examples. |
| [Security notes](security.md) | What to know before exposing AgentHive: auth modes, per-component privileges, RBAC, network policies, API keys. |
| [Architecture](architecture.md) | How it works inside, design decisions, and how each feature was verified. |
| [Storage](storage.md) | Where AgentHive stores records, credentials, task data and persistent volumes; retention and backup boundaries. |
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
