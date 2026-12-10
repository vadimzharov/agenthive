# Toolbox

The Toolbox adds a set of development tools to the agent's container:
`git`, `ssh`, `kubectl`, `helm`, `buildctl`, `crane`, compilers, package
managers, and more. It comes from the `agent-tools` image, mounted at
`/opt/agent-tools`.

The Toolbox is enabled by default on every agent. Without it, the agent can
chat and edit files in `/workspace`, but AgentHive rejects repository
clones, attached SSH credentials, and capabilities that need toolbox
binaries.

## How to enable and configure

The Toolbox row appears by default on the **Capabilities** step. To remove
it, click **Remove** on the Toolbox row. To add it back, use **Add a
capability** and select **Toolbox**.

**Configure** on the Toolbox row lets you pick:

- **Toolbox image**: from the images an admin configured on
  [the Harness page](../../admin/harness-page.md#toolbox).
- **Delivery method**:
  - **Copy** (default): the toolbox is copied into the agent's pod when it
    starts. Works on any cluster.
  - **Image volume**: mounts the toolbox image directly as a volume. Needs
    cluster support for image volumes.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent and task
- **Toolbox**: the Toolbox itself (this is the toolbox)

## Security

Removing the Toolbox limits the tools available to the agent, but it
doesn't sandbox it. The agent still runs code: Claude Code and Codex
containers keep `node` and `npm` from their vendor image, opencode keeps
its own runtime, and network egress is open. Use a RuntimeClass (gVisor,
Kata) and an egress NetworkPolicy for stronger isolation. See
[the security model](../../concepts/security-model.md).

## Fleet settings

Admins manage toolbox images on the Harness page under **Toolbox**. The
default image is what new agents get. Per-agent, the **Configure** dialog
can pick a different image. The **Agent runtime** setting on the same tab
controls the base image every agent pod runs from (tini, tmux, ttyd, and
the CLIs), regardless of toolbox state.

## See also

- [The harness](../../concepts/harness.md): the minimal base and toolbox
  layers
- [The Harness page](../../admin/harness-page.md#toolbox): managing toolbox
  images
