# Toolbox

The Toolbox adds shared command-line tools to the agent's container. Choose
the toolbox image that fits the work: **Developer** for general development,
**Minimal** for orchestration and light editing, or **Kubernetes** for
cluster debugging. The image is mounted at `/opt/agent-tools`.

| Image | Use it for | Commands it provides |
|---|---|---|
| **Developer** (default on a new install) | General development | `git`, `ssh`, `gh`, `curl`, `jq`, `bash`, `less`, `diff`, `patch`, `find`, `grep`, `lsof`, `python3`, `skopeo`, `go`, `gofmt`, `golangci-lint`, `gcc`, `make`, `node`, `npm`, `tmux`, `ttyd`, `vim`, `kubectl`, `helm`, `crane`, `buildctl` |
| **Minimal** | Orchestrator agents and light editing | `git`, `ssh`, `gh`, `curl`, `jq`, `bash`, `less`, `diff`, `patch`, `find`, `grep`, `lsof` |
| **Kubernetes** | Kubernetes cluster debugging | `git`, `ssh`, `gh`, `curl`, `jq`, `bash`, `less`, `diff`, `patch`, `find`, `grep`, `kubectl`, `helm`, `kustomize`, `stern`, `k9s`, `kubectx`, `kubens`, `yq`, `crane`, `dig`, `nslookup`, `openssl`, `nc`, `vim`, `lsof` |

An administrator can edit the command list for each catalog entry. Entries
with no declared list, including custom entries, aren't checked for
capability compatibility.

The Toolbox is enabled by default on every agent. Without it, the agent can
chat and edit files in `/workspace`, but AgentHive rejects repository
clones, attached SSH credentials, and capabilities that need toolbox
binaries.

## How to enable and configure

The Toolbox row appears by default on the **Capabilities** step. To remove
it, click **Remove** on the Toolbox row. To add it back, use **Add
capability** and select **Toolbox**. On an existing agent, the change applies
when you restart it.

Without the Toolbox, capabilities that need it turn red with "Needs the toolbox,
which is removed", and you can't create the agent until you remove them or add
the Toolbox back. code-server, Kubernetes awareness and opencode's terminal work
either way.

![Toolbox removed: capabilities in red, Create disabled](../../images/toolbox-off.png)

**Configure** on the Toolbox row lets you pick:

![Toolbox image picker listing the tools that Developer, Minimal and Kubernetes include](../../images/toolbox-image-picker.png)

- **Toolbox image**: from the images an admin configured on
  [the Harness page](../../admin/harness-page.md#toolbox).
- **Delivery method**:
  - **Copy**: the toolbox is copied into the agent's pod when it starts.
    This works on every cluster and is the default unless an administrator
    sets another default in `instanceDefaults.toolsDeliveryMode`.
  - **Image volume**: mounts the toolbox image directly as a volume. It needs
    Kubernetes and the container runtime on the selected node to support image
    volumes. See [Troubleshooting](../../reference/troubleshooting.md#an-agent-does-not-start-with-image-volume-delivery) if an agent with this mode does not start.

An administrator can set `instanceDefaults.toolsDeliveryMode` in the
AgentHive Helm chart to choose the default for new agents. A choice made for
an agent takes precedence. Existing agents keep their saved mode when
AgentHive is upgraded.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent and task
- **Toolbox**: the Toolbox itself (this is the toolbox)

## Choosing an image for capabilities

Some capabilities need commands from the selected toolbox. Docker build
needs `buildctl`; Kubernetes sandbox needs `kubectl` and `helm`; Browser and
Browser headless need `node`; AgentHive access and AgentHive docs need
`curl` and `jq`; Telegram needs `curl`. The
dialog disables an incompatible capability and explains which command is
missing. Creating or editing an agent through the API checks the same
requirements. For example, the server returns `capabilities.buildkit: needs
buildctl, which the toolbox image "Minimal" doesn't include: choose another
toolbox image, or turn buildkit off` when BuildKit is enabled with the Minimal
image.

Choose **Developer** for capabilities that need development tools, or
**Kubernetes** for Kubernetes sandbox. You can also choose a smaller image
for a child agent that only coordinates work or edits files. See [AgentHive
access](agenthive-access.md#choose-a-toolbox-for-child-agents).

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
