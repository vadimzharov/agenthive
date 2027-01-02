# AgentHive documentation

The published site (`mkdocs.yml`) is organized by what the reader is doing,
and the folders follow its navigation: `get-started/` (a first-time walkthrough), `use/` (working with agents),
`examples/` (complete setups to copy),
`admin/` (running AgentHive), `concepts/` (how it works), `reference/`
(detailed reference) and `api/` (the REST API and its guides). If you move
or rename a published page, add its old URL to `REDIRECTS` in
`mkdocs_hooks.py` (or `SPLIT_REDIRECTS`, with each old section, when you
split a page) so existing links keep working, and
update any app deep links in `web/src/lib/docsLinks.js` and
`internal/instances/catalog.go`.

Writing or changing a page? Read [`AGENTS.md`](AGENTS.md) first: who each
folder is for, the style and terminology rules, and how to check a change.

| Page | What's in it |
|---|---|
| [Install in 5 minutes](get-started/install.md) | Get started: a port-forward install with local sign-in, and adding a user. |
| [Your first agent](get-started/first-agent.md) | Get started: SSH key, gateway key, an opencode agent on a repository, asking it something. |
| [Your first task](get-started/first-task.md) | Get started: a task agent, Re-run, and a task on a persistent agent. |
| [Install AgentHive](admin/install.md) | Install with Helm; Ingress vs. HTTPRoute; namespaces AgentHive creates; the built-in docs site. |
| [Sign-in setup](admin/sign-in.md) | `auth.mode`: local accounts, an authenticating proxy, switching modes. |
| [Network isolation](admin/network.md) | NetworkPolicies between agents, restricting access to AgentHive, agent egress presets. |
| [Upgrade AgentHive](admin/upgrade.md) | Before, during and after an upgrade, and rolling back. |
| [Upgrade notes by version](admin/upgrade-notes.md) | Extra steps for particular versions, newest first. |
| [Uninstall AgentHive](admin/uninstall.md) | Remove AgentHive cleanly. |
| [Back up and restore](admin/backup-and-restore.md) | Make an encrypted control-plane backup and recover AgentHive after losing a control plane or cluster. |
| [Use AgentHive](use/index.md) | What to set up before the first agent, and a map of the UI. |
| [Teams](use/teams.md) | Put agents in a team, so that they ask each other. |
| [Use Chat in Telegram](use/chat-telegram.md) | Link a Telegram account, answer your agents' questions there and write to them. |
| [Agents and the Hive view](use/agents.md) | The Agents table, phases, stop/start, restarts and updates, the Hive view. |
| [Work with an agent](use/agent-page.md) | An agent's page: TTY, Bash, uploads, Browser, Status. |
| [Images](use/images.md) | Get help with a recipe or a failed image build. |
| [Ask helper](use/ask-helper.md) | Ask about the page you are on, and see what is sent. |
| [Put an app on a URL](use/publish-an-app.md) | Let an agent deploy an app to its sandbox and open it to other people. |
| [Tasks](use/tasks.md) | Task agents and tasks queued on persistent agents. |
| [Examples](examples/index.md) | Overview of the complete setups to copy. |
| [Permanent workers](examples/permanent-workers.md) | Child agents that stay running: a developer and reviewer pair, and one ongoing conversation. |
| [An orchestrator that delegates issues](examples/orchestrator.md) | A persistent orchestrator assigns repository issues to worker agents and reviews their pull requests. |
| [Templates](use/templates.md) | Save and manage reusable agent setups. |
| [Delegating to child agents](api/guides/delegating-to-child-agents.md) | API workflow for child task handoffs, bounded waits, and reruns. |
| [Credentials, repositories and saved configs](use/credentials.md) | The library pages users attach to agents. |
| [Webhooks](use/webhooks.md) | Create and manage webhooks that let other systems start agent work. |
| [API keys](use/api-keys.md) | Create, use, replace and revoke personal API keys. |
| [Users and access](admin/users-and-access.md) | Roles, owners, field gating, API keys. |
| [The Harness page](admin/harness-page.md) | Agent definitions, capability catalog, toolbox images, custom skills. |
| [Images](admin/images.md) | Build custom images, manage recipes and builds, and add toolbox images to the catalog. |
| [Create your own agent](admin/create-your-own-agent.md) | Define, validate and use a custom coding agent. |
| [Settings](admin/settings.md) | The fleet-wide Settings page. |
| [Set up Chat](admin/chat.md) | Turn on the chat service and connect a Telegram bot. |
| [Set up Ask helper](admin/ask-helper.md) | Create and select the helper agent, choose its model. |
| [Create an agent](use/create-agent.md) | Step-by-step guide to the create dialog, and what to do when creating fails. |
| [Edit an agent](use/edit-agent.md) | What you can change later, when it applies, and missing credentials. |
| [All agent options](reference/agent-options.md) | Every setting in the create and edit dialog. |
| [API reference](api/index.md) | Interactive route reference; API client guides are under `api/guides/`. |
| [Webhook definitions](api/guides/webhooks.md) | Manage webhook definitions, write-only secrets, filters, variables, and dry-run tests through the API. |
| [Security model](concepts/security-model.md) | What keeps an agent contained and what it can still do, in plain language. |
| [Agents](concepts/agents.md) | Agent types, modes, saved configs, and what persists. |
| [Security reference](reference/security.md) | Auth internals, access control, privileges, RBAC and compromise impact, network policies, API keys, audit log. |
| [Architecture](architecture.md) | How it works inside, design decisions, and how each feature was verified. |
| [The harness](concepts/harness.md) | How each agent's isolated environment is built, and what every agent gets by default. |
| [Agent lifecycle](concepts/agent-lifecycle.md) | How changes, updates and restarts reach a running agent. |
| [Design](concepts/design.md) | Public overview of AgentHive components, agent creation, state, capabilities and design decisions. |
| [External URLs](use/external-urls.md) | Reaching an agent's terminal, web UI or browser from outside the dashboard. |
| [Capabilities](use/capabilities/index.md) | What capabilities are, the full list with links to detailed guides. |
| [Toolbox](use/capabilities/toolbox.md) | The agent-tools image: git, ssh, kubectl, buildctl, compilers. |
| [Terminal](use/capabilities/terminal.md) | The optional terminal for opencode; built in for terminal agents. |
| [Browser](use/capabilities/browser.md) | Chromium with a noVNC desktop, driven by the agent via CDP. |
| [Browser (headless)](use/capabilities/browser-headless.md) | Headless Chromium for the agent only, no desktop. |
| [code-server IDE](use/capabilities/code-server.md) | VS Code in the browser sharing the workspace. |
| [Web share](use/capabilities/web-share.md) | Read-only web server for `/workspace/public`. |
| [Docker build (BuildKit)](use/capabilities/docker-build.md) | buildkitd for building and pushing container images. |
| [Container registry](use/capabilities/container-registry.md) | In-cluster registry for push/pull. |
| [Kubernetes sandbox](use/capabilities/k8s-sandbox.md) | A dedicated namespace for deploying workloads. |
| [Kubernetes awareness](use/capabilities/k8s-awareness.md) | Informational skill about the K8s environment. |
| [AgentHive access](use/capabilities/agenthive-access.md) | Lets an agent create and manage child agents. |
| [Chat](use/capabilities/chat.md) | Lets a persistent agent ask its owner a question and continue with the answer, and lets the owner give it work. |
| [AgentHive docs](use/capabilities/agenthive-docs.md) | Lets an agent read the documentation served by this install. |
| [Telegram](use/capabilities/telegram.md) | Send one-way messages and files to a Telegram chat. |
| [Storage](reference/storage.md) | Where AgentHive stores records, credentials, task data and persistent volumes; retention and backup boundaries. |
| [AgentDefinition](reference/agent-definition.md) | Fields, defaults, validation rules and template data for agent definitions. |
| [Egress preset](reference/egress-preset.md) | EgressPreset CRD fields, attach modes, host name rules, and kubectl examples. |
| [Agent environment variables](reference/agent-environment.md) | Variables AgentHive sets in agent pods and names users cannot override. |
| [The `ah` CLI](reference/cli.md) | Install and use the AgentHive CLI, with command reference and download details. |
| [Chart values](reference/chart-values.md) | Admin-set values for the AgentHive Helm chart and their defaults. |
| [Troubleshooting](reference/troubleshooting.md) | Common agent, sign-in, network, upload and update problems, organized by symptom. |
| [Glossary](reference/glossary.md) | Plain-language definitions of AgentHive and Kubernetes terms used across the guides. |
| [Development](development.md) | Running from source, repo layout, frontend stack. |
| [Known gaps](roadmap.md) | Accepted limitations and the natural next steps. |
| [Design: Ask helper](design/ask-helper.md) | Agreed (#1015): ask a shared helper agent about what's on screen, from any page. |
| [Design: chat and teams](design/messaging.md) | Agreed (#103, #190): agents ask you from their terminal and you answer in the UI or Telegram; chat with your agents; teams of agents that talk to each other. |
| [Design: custom capabilities](design/custom-capabilities.md) | Proposal (#192): admins add their own capabilities, a skill with sidecars first and Helm charts later. |
| [Design: the egress proxy](design/egress-proxy.md) | Agreed (#1007): one controlled and logged way to the internet for agents. |
| [Design: sign-in for external URLs](design/external-url-sign-in.md) | Agreed (#1217, #736): AgentHive sign-in on an agent's external URL, and extension pages inside AgentHive. |
| [Design: webhooks](design/webhooks.md) | Agreed (#678): start agent work from GitHub, GitLab, Alertmanager or any other system. |
| [Design: backup and restore](design/backup-restore.md) | Agreed (#985): an encrypted backup of AgentHive's configuration, and restoring it without restarting running agents. |
| [Design: CRDs and a reconcile loop](design/operator.md) | Proposal (#135): move instance state to CRDs with a controller, keep Helm and no external DB. |

Also in the repo root:

- [`agentic-install.md`](../agentic-install.md) and
  [`agentic-upgrade.md`](../agentic-upgrade.md): install and upgrade guides
  written for AI coding agents.
- [`AGENTS.md`](../AGENTS.md): rules for coding agents (and humans) changing
  this repo.
- [`RELEASING.md`](../RELEASING.md): how releases are cut and published.
