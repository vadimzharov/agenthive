# code-server IDE

The code-server IDE adds a VS Code-like web interface as a sidecar
container, sharing the agent's workspace. A human can inspect or edit
files while the agent works. code-server has its own persistent volume
(2 Gi) for its settings and extensions.

## How to enable and configure

Add **code-server IDE** on the **Capabilities** step. Open **Configure** to
set its external URL:

When a default domain is configured, adding code-server preselects its URL.
You can untick it before saving. Without a domain, it starts unchecked.
Existing agents and saved templates keep their saved exposure setting.

- Tick the checkbox and either type a hostname or tick **Generate default
  hostname** for `hive-<id>-code.<domain>`.
- Leave it empty for no external URL.

**Important**: turning code-server on or off can fail on existing agents
because it changes the agent's Kubernetes StatefulSet volume claims, which
are immutable. If the save fails, you may need to delete and recreate the
agent.

## How to access it

code-server has no tab inside AgentHive. You must set an external URL to
reach it. The address asks for a password; copy it from the Agents table's
**Copy code-server password** button.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent only
- **Toolbox**: no

## Security

code-server runs non-root with all capabilities dropped. It only serves
the VS Code web UI. It shares the agent's workspace PVC, so it can see
(and potentially modify) the same files the agent works on.

## Fleet settings

Admins can configure the code-server image and resource limits on the
Harness page under **Capabilities → code-server IDE → Fleet settings**.

## See also

- [External URLs](../external-urls.md): setting up the code-server hostname
