# code-server IDE

The code-server IDE adds a VS Code-like web interface as a sidecar
container, sharing the agent's workspace. A human can inspect or edit
files while the agent works. code-server has its own persistent volume
(2 Gi) for its settings and extensions.

## How to enable and configure

Add **code-server IDE** on the **Capabilities** step. Open **Configure** to
set its external URL:

- Tick the checkbox and either type a hostname or tick **Generate default
  hostname** for `hive-<id>-code.<domain>`.
- Leave it empty for no external URL.

Turning code-server on or off updates the pod and may restart it. Its data uses a standalone persistent volume, so this does not replace StatefulSet claim templates.

## How to access it

code-server has no tab inside AgentHive. You must set an external URL to
reach it. The address asks for a password; copy it from the Agents table's
**Copy code-server password** button.

## Prerequisites

- **Agent type**: Claude Code, Codex, and pi
- **Mode**: persistent only
- **Toolbox**: no

## Security

code-server runs as UID/GID 1000 with all capabilities dropped. It shares the agent's workspace PVC, so it can see and modify the same files the agent works on.

In **Configure**, owners may enable **Use the agent’s configuration**. This is off by default and applies only to Claude Code, Codex and pi. When enabled, the IDE inherits the agent's environment and credentials, config and home volumes, and read-only tool mounts. IDE users can act with those credentials; protect the IDE password and only enable this for trusted users. The IDE password takes precedence over an agent variable named `PASSWORD`. The IDE's own persistent data remains at `/home/coder/.local/share/code-server` when inheritance is off; inherited mode places it in the agent home at `$HOME/.local/share/code-server-agenthive`.

Inherited mode uses the separate **Inherited resources** fleet setting (3Gi memory limit by default); otherwise the existing resource setting applies. Open VSX egress is permitted for extension installation.

## Fleet settings

Admins can configure the code-server image, standard resources, and inherited-mode resources on the Harness page under **Capabilities → code-server IDE → Fleet settings**.

## See also

- [External URLs](../external-urls.md): setting up the code-server hostname
