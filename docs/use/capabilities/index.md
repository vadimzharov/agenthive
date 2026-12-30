# Capabilities

A capability is an independently toggleable addition to an agent's environment:
a sidecar container, a separate namespace, a Kubernetes RBAC grant, or
a skill the agent reads at startup. Every agent starts from a minimal,
unprivileged base. Capabilities are opt-in, scoped, and visible on the
agent's page as labeled hexagons on the
[Hive view](../agents.md#hive-view).

An administrator can review the catalog, edit fleet settings, and change
built-in skills on [the Harness page](../../admin/harness-page.md#capabilities-catalog).
See [the harness](../../concepts/harness.md) for the model behind it.

## Adding a capability

On the **Capabilities** step of the create or edit dialog, click **Add
capability** to open the picker. Search by name or filter by category.
Each row shows its tier (Core or Extension), source (Built-in), and an
**Add** button. After adding, open **Configure** on the capability's row
to set its options (external URL, image, per-agent settings).

Some capabilities require the **Toolbox** (the agent-tools image). If you
remove the Toolbox from an agent, those capabilities turn red and the
dialog won't let you create or save. Some capabilities also require
specific environment credential keys. The capability's row names the keys
it needs; without them the row turns red and the dialog shows which keys
are missing.

![The capability picker, with search and categories](../../images/new-instance-capability-picker.png)

On a persistent agent you can add, configure and remove capabilities later with
**Edit**. Capabilities the agent already has keep their saved settings when you
edit the agent or customize a template.

## Built-in capabilities

| Capability | What it adds | Modes | Requires toolbox |
|---|---|---|---|
| [Toolbox](toolbox.md) | `git`, `ssh`, `kubectl`, `helm`, `buildctl`, compilers and more | persistent, task | — |
| [Terminal](terminal.md) | An optional terminal for opencode agents | persistent (opencode only) | No |
| [Browser](browser.md) | A Chromium browser the agent controls, with a noVNC desktop | persistent, task | Yes |
| [Browser (headless)](browser-headless.md) | Headless Chromium for the agent only, no desktop | persistent, task | Yes |
| [code-server IDE](code-server.md) | VS Code in the browser sharing the agent's workspace | persistent | No |
| [Web share](web-share.md) | A read-only web server that serves `/workspace/public` | persistent | No |
| [Docker build (BuildKit)](docker-build.md) | A buildkitd for building and pushing container images | persistent, task | Yes |
| [Container registry](container-registry.md) | An in-cluster container registry for push/pull | persistent, task | Yes |
| [Kubernetes sandbox](k8s-sandbox.md) | A dedicated namespace the agent can deploy workloads into | persistent, task | Yes |
| [Kubernetes awareness](k8s-awareness.md) | An informational skill about the agent's K8s environment | persistent, task | No |
| [AgentHive access](agenthive-access.md) | Lets an agent create and manage child agents | persistent, task | Yes |
| [Chat](chat.md) | Lets a persistent agent ask its owner and continue with an answer | persistent | No |
| [AgentHive docs](agenthive-docs.md) | Lets an agent read the documentation served by this install | persistent, task | Yes |
| [Telegram](telegram.md) | Send one-way messages and files to a Telegram chat | persistent, task | Yes |

## I want an agent that…

| Goal | Capability | Page |
|---|---|---|
| has common command line tools such as `git`, `ssh`, `kubectl` and `helm` | Toolbox | [Toolbox](toolbox.md) |
| has an interactive terminal in the browser | Terminal | [Terminal](terminal.md) |
| controls a browser with a visible desktop | Browser | [Browser](browser.md) |
| controls Chromium without a desktop | Browser (headless) | [Browser (headless)](browser-headless.md) |
| edits its workspace in a browser based IDE | code-server IDE | [code-server IDE](code-server.md) |
| serves files from `/workspace/public` for read-only viewing | Web share | [Web share](web-share.md) |
| builds and pushes container images | Docker build (BuildKit) | [Docker build (BuildKit)](docker-build.md) |
| pushes or pulls images through an in-cluster registry | Container registry | [Container registry](container-registry.md) |
| deploys workloads into its own Kubernetes namespace | Kubernetes sandbox | [Kubernetes sandbox](k8s-sandbox.md) |
| reads information about its Kubernetes environment | Kubernetes awareness | [Kubernetes awareness](k8s-awareness.md) |
| creates and manages child agents | AgentHive access | [AgentHive access](agenthive-access.md) |
| reads the documentation for this AgentHive install | AgentHive docs | [AgentHive docs](agenthive-docs.md) |
| asks me a question and continues with my answer, also in Telegram | Chat | [Chat](chat.md) |
| sends one-way messages and files to a Telegram chat | Telegram | [Telegram](telegram.md) |

## Custom capabilities

Custom capabilities aren't available yet. The **New capability** button on
the Harness page is disabled.

## Fleet settings

Fleet-wide settings for each capability (images, resource limits, isolation
mode, quotas) are managed on the Harness page under **Capabilities**.
Settings apply when agents are next created or updated. See
[the Harness page](../../admin/harness-page.md#capabilities-catalog) for
how to change them.

## See also

- [Create an agent](../create-agent.md#step-3-capabilities): which capabilities
  to pick for a new agent
- [The harness](../../concepts/harness.md): how each agent's environment is
  assembled from a minimal base with capabilities added on demand
- [The Harness page](../../admin/harness-page.md): managing the capability
  catalog, toolbox images, and skills
- [External URLs](../external-urls.md): giving a capability its own public address
- [Security model](../../concepts/security-model.md): what keeps agents contained
