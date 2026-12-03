# AgentHive

AgentHive runs Claude Code, Codex CLI and opencode on your own Kubernetes
cluster, each agent in its own sandbox, all of them from one web UI. Every
agent starts from a minimal base with no cluster access and no secrets, and
gets only the tools, capabilities, repositories and credentials you give it.

This site documents the version of AgentHive that serves it.

## Use AgentHive

- [UI guide](ui-guide.md): a tour of the web UI, from the agents table to
  the terminal, tasks, credentials and settings.
- [Create and edit an agent](use/create-edit-agent.md): every option in the
  create dialog, step by step.
- [External URLs](use/external-urls.md): reach an agent's terminal, web UI
  or browser from outside the dashboard.

## Administer

- [Installation](installation.md): install with Helm, expose the UI, choose
  an auth mode, upgrade and uninstall.
- [Security notes](security.md): read this before exposing AgentHive to
  anyone else.
- [Storage](admin/storage.md): where AgentHive keeps its data, and what is
  kept or deleted with an agent.

## Concepts

- [The harness](concepts/harness.md): how AgentHive builds an isolated
  environment for each agent, and what every agent gets by default.
- [Agent lifecycle](concepts/agent-lifecycle.md): how changes, updates and
  restarts reach a running agent.

## API

- [API home](api/index.md): the interactive REST API reference and the API
  guides for scripting AgentHive.
