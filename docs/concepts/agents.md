# Agents

An agent is a coding environment managed by AgentHive. Each agent gets its
own Kubernetes namespace (`hive-<id>`) containing its workload, configuration,
workspace and any enabled capabilities. Its pod runs the selected vendor
image, the AgentHive runtime, and the optional toolbox. The [harness](harness.md)
explains how those pieces fit together; the [design overview](design.md)
covers the wider system.

## Choose an agent type

The table describes the built-in definitions. Administrators can add
more agent types by creating definitions; see
[Create your own agent](../admin/create-your-own-agent.md).

| Built-in definition | Default image | How you use it | Sign-in and gateway access | Saved config |
|---|---|---|---|---|
| **opencode** | Image pinned in its definition | Web UI, with an optional terminal | Sign in with an opencode provider, or attach `LLM_API_KEY` for the configured gateway | Config files such as agents, commands, plugins and themes; no login or session history |
| **Claude Code** | `node:22-alpine` | Terminal | Sign in with a Claude subscription, or attach `ANTHROPIC_API_KEY` for the configured gateway | Login and session history |
| **Codex CLI** | `node:22-alpine` | Terminal | Sign in with a ChatGPT account, or attach `LLM_API_KEY` for the configured gateway | Login and session history |
| **pi** | `node:24-alpine` | Terminal | Run `/login` in the terminal, or attach `LLM_API_KEY` for the configured gateway | Login, settings and session history |

The gateway key names above apply to AgentHive's built-in gateway wiring.
For pi, AgentHive generates `models.json`; its selected gateway model becomes
the default at creation. Later gateway changes do not update pi's default,
which you can change with `/model`. See [agent types](../reference/agent-options.md#agent-type),
[LLM gateway](../reference/agent-options.md#llm-gateway), and [saved
configs](../use/credentials.md#saved-configs) for setup details.
Custom definition behavior, including its command, gateway environment and
saved config compatibility, comes from its fields; see the
[AgentDefinition field reference](../reference/agent-definition.md).

## Choose how the agent runs

- **Persistent agent:** stays available for ongoing interactive work. Its
  workspace, configuration and data volumes survive pod restarts. Use this
  when you want to return to the same environment.
- **Task agent:** runs written instructions to completion, then stops. Its
  workspace remains available while the task agent exists, so you can inspect
  the result or re-run the task. Configuration and data are temporary unless
  restored from a saved config.
- **Task on a persistent agent:** runs detached work alongside the persistent
  agent's interactive session, using that agent's environment. The agent
  itself remains available when the task finishes.

See [Tasks](../use/tasks.md) for the differences and workflow.

## What survives a restart?

For a persistent agent, the workspace, configuration and data volumes survive
pod restarts. The agent process state and `/tmp` do not. Uploaded files in the
agent's usual uploads folder are stored under its data volume. The
[agent page](../use/agent-page.md#files) describes where uploads go and how to
manage files.

A task agent keeps its workspace while the task agent exists. Its config and
data are temporary unless a saved config was restored; task re-runs reuse the
workspace and any restored config volume. Temporary files such as `/tmp` do
not persist.

Deleting an agent removes its namespace and its ordinary volumes. With volume
retention set to **Retain**, persistent volumes are kept for an administrator
to handle separately. See [Storage](../reference/storage.md#persistent-volumes-and-deletion)
for deletion and retention details.

## Saved configs

A saved config is a snapshot you can choose when creating another agent of the
same type. Claude Code, Codex and pi snapshots include login and session history;
opencode snapshots include config files such as agents, commands, plugins and
themes, but no login or session history. The snapshot is copied into the new
agent's config storage and does not remain linked to the snapshot.
See [Restore from a saved config](../reference/agent-options.md#restore-from-saved-config)
for the details and limits for each type.
