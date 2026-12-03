# Create and edit an agent

This guide walks through the create dialog step by step, explains each
option, and covers the differences in edit mode. The [UI guide](ui-guide.md)
covers the rest of the admin interface.

## Before you start

You need a running AgentHive installation. See
[Installation](installation.md). The screenshots come from a demo install
with throwaway data (`example.com` hostnames, fake credentials).

## Step 1: Agent

![Agent step — name, type, mode, LLM gateway](images/new-instance.png)

### Name

A DNS-1123 label (lowercase letters, digits, hyphens, up to 63 characters).
Used as the display name and lookup key. **Cannot be changed after creation**
— it is not present in the update request.

Each instance gets its own Kubernetes namespace, `hive-<id>`, where the ID is
a random 12-character string chosen by AgentHive. The instance name is never
used as a Kubernetes object name.

### Agent type

One of three options, chosen at creation:

| Type | UI | Config file | Default image |
|---|---|---|---|
| **opencode** | Web UI + optional terminal | `opencode.json` | `ghcr.io/anomalyco/opencode:latest` |
| **Claude Code** | Terminal only | `.claude/commands` / settings | `node:22-alpine` |
| **Codex CLI** | Terminal only | `.codex/config.toml` | `node:22-alpine` |

Agent type is **create-only** — it cannot be changed after creation. The
dialog locks it with a "set at creation" indicator in edit mode.

### Mode {#mode}

- **Persistent** — a StatefulSet that runs until you delete it. Normally
  has persistent config, data, and workspace volumes. Capability availability
  can depend on mode, toolbox, role, cluster features, and fleet settings.
- **Task** — a one-shot Job that runs once and exits. Requires
  **Task instructions**, for example: `Run the test suite and summarize
  failures.` Task Jobs run the agent non-interactively without an agent TTY
  service. The dashboard may list a **TTY** tab, but task pods do not run
  ttyd. The **Bash** tab can open a shell in the running task pod. Pod tabs
  cannot connect once the task finishes. No public hostnames are generated.
  Browser can be enabled for CDP automation; task mode has no browser web
  UI, Service, or external browser URL. The dashboard may list a Browser tab
  while the task is running, but no task-mode Browser Service backs it.
  Enabling Browser requires Kubernetes ≥ 1.29 for native sidecar support.
  Config and data use `emptyDir` volumes, which last until the Job pod is
  deleted; workspace uses a PVC for inspection and reruns. A restored config
  also uses a PVC. Task instances cannot be edited after creation; rerun with
  new instructions or create a replacement instance to change other settings.
  See [Storage](storage.md) for details.

### LLM gateway {#llm-gateway}

Set a Base URL and model list to use an OpenAI- or Anthropic-compatible
gateway. You can pick a saved endpoint from Settings → LLM gateway
endpoints (which fills these fields), or type them in as a custom URL.
These values are copied into the instance; later edits to the saved
endpoint do not change existing agents. Leave the fields empty to use
the agent's own provider configuration.

The endpoint stores its Base URL and models, not a key. For the built-in
gateway wiring, attach an environment credential named `LLM_API_KEY` for
opencode and Codex, or `ANTHROPIC_API_KEY` for Claude. Its value must match
the gateway's configured authentication. General env credentials can also
carry other variables, but AgentHive does not configure arbitrary gateway
auth schemes: use the relevant agent/provider configuration or login flow
when it expects different headers or credentials. See
[Credentials](#step-5-credentials).

**LLM set default** (opencode only). When checked, the configured gateway
provider/model is selected by default for new opencode sessions. This is
a create-only setting; after creation, change the model in `opencode.json`
or the opencode UI.

### Runtime class {#runtime-class}

Optional. A configured RuntimeClass can change the runtime used for this
pod. You can change the selected class after creation (which rolls the pod),
subject to user-field gating; the edit request cannot clear an existing class
back to the cluster default.
Runtime classes are not a complete security boundary; see
[Security notes](security.md) for the threat model.

### Agent image {#agent-image}

The container image the agent runs. Defaults depend on agent type
(opencode: `ghcr.io/anomalyco/opencode:latest`; Claude/Codex:
`node:22-alpine`). Can be changed after creation. Non-admin users may
have this field gated by [user-field-gating setting](api/index.md).

### Agent tools (toolbox) {#agent-tools-toolbox}

The `agent-tools` image adds `git`, `ssh`, `kubectl`, `helm`, `buildctl`,
`crane`, compilers, and other development tools. Enabled by default.

Two delivery modes are available:

- **Copy** — an init container copies the toolbox into the agent's filesystem. Works on any cluster.
- **Image volume** — mounts the toolbox image directly as a volume. Requires cluster support for image volumes.

When the toolbox is off, the agent can still chat and edit files, but
AgentHive rejects managed repository clones, attached SSH credentials,
and enabled capabilities that depend on toolbox binaries. Existing SSH
credentials cannot remain attached with the toolbox disabled. See
[The configurable harness](harness.md) for the full security model and
known gaps.

### Storage {#storage}

Three storage size fields are shown in Advanced settings. Persistent agents
use all three as PVC sizes. Task mode uses the workspace size for its
workspace PVC; config uses a PVC only when restored from a saved config,
using the Config size setting. Task mode has no data PVC:

| Volume | Purpose | Persistent agent | Task mode |
|---|---|---|---|
| **Config** | Agent config files and login state | PVC; survives pod restart | `emptyDir`, unless restored from a saved config (then a PVC) |
| **Data** | Agent data/state | PVC; survives pod restart | `emptyDir`; lasts until the Job pod is deleted |
| **Workspace** | Cloned repositories and working files | PVC; survives pod restart | PVC; available for inspection and reruns |

Config and data use `emptyDir` in task mode, except restored config uses a
PVC; workspace always uses a PVC. The size fields can be submitted on edit,
but updating a persistent agent re-renders the StatefulSet's claim
specifications. Kubernetes treats those specifications as immutable, so a
size change can cause the Helm update to fail instead of resizing existing
PVCs. Task workspace PVCs are created by an install-only hook, and restored
config PVCs are created before install; neither is resized by the edit path.
The StorageClass is **create-only**. PVC growth through a separate supported
PVC expansion operation depends on StorageClass/provider support; shrinking
claims is not supported. See [Storage](storage.md)
for retention behavior and the full volume inventory.

### Resources {#resources}

The **Resources** block in Advanced sets CPU request, memory request, and
memory limit for the main agent container. Placeholders show the current
default for the selected agent type; leave a field empty to use that default
when creating an agent. Editing starts with the instance's saved values.
Resource quantities use Kubernetes quantity syntax. A memory request cannot
exceed its memory limit. Namespace quotas can still prevent scheduling; check
Harness → Namespace defaults when an agent remains pending. Changing any of
these values updates the pod template and marks the agent Restart pending;
restart the agent to apply the new resources.

### Volume retention {#volume-retention}

- **Delete** (default) — AgentHive does not change the PV reclaim policy;
  whether backing storage survives PVC deletion depends on the PV and
  StorageClass reclaim behavior.
- **Retain** — before namespace deletion, AgentHive marks eligible bound
  config, data, workspace, and code-server-data PVs `Retain`. They remain
  `Released`; BuildKit cache and registry PVs are not included. See
  [Storage](storage.md) for the full lifecycle.

Changeable after creation, but only takes effect at delete time.

### Exposure

For persistent agents, the main UI hostname (opencode web UI or the
Claude/Codex terminal). Claude/Codex's main terminal hostname is configured
through the Terminal capability's TTY surface; opencode's web UI hostname is
set here. Browser, code-server, and opencode's optional ttyd terminal have
external-host controls in their capability settings. For each supported
surface, choose:

1. **Custom hostname** — type any valid hostname.
2. **Generate default hostname** — `hive-<id>-<suffix>.<domain>`, where
   the domain comes from Settings → Domain.
3. **No hostname** — that surface has no public hostname. AgentHive's
   embedded terminal, Bash, and supported Browser surfaces remain available;
   opencode's main web UI itself is not embedded.

Task mode never gets generated hostnames. See
[External URLs](external-urls.md) for the full hostname model,
default-exposure settings, and conflict handling.

### Surface passwords

The server password protects opencode's web UI and its optional ttyd terminal;
for Claude Code and Codex it protects their ttyd terminal. If left blank,
AgentHive generates it. Browser and code-server have separate surface
passwords. These instance passwords are separate from the general Credentials
library. Task rows do not show password copy actions. The Agents table's
explicit **Copy … password** actions fetch passwords for externally exposed
surfaces on demand; embedded surfaces use AgentHive's proxy and need no copy
action. These buttons do not expose attached SSH, environment, or registry
credential values. Passwords are a convenience, not internet-grade
authentication; put a real authenticating proxy in front of exposed surfaces.
See [External URLs](external-urls.md#passwords-and-authentication) and
[Security notes](security.md). Changeable after creation.

### opencode.json (opencode only) {#opencode-json}

Custom `opencode.json` configuration, available on create and edit. The
editor shows which keys are managed by AgentHive (e.g. with a gateway,
`apiKey` references `{env:LLM_API_KEY}`). Managed gateway keys are regenerated
on update; custom keys are merged in.

See the [API reference](api/index.md) for merge rules.

### Restore from saved config

Start a new agent from a previously saved configuration snapshot. Available
only on create, for persistent and task modes, with a matching agent type.
The restore creates a config PVC; task reruns reuse that PVC rather than
restoring again. Claude/Codex snapshots include login and session history;
opencode snapshots include config files only. Changes to an existing
instance's config are separate from the saved snapshot; update the saved
snapshot explicitly from its file editor when needed.

![Restore from saved config](images/new-instance-advanced.png)

## Step 2: Repositories {#step-2-repositories}

![Repositories step](images/new-instance-repositories.png)

Attach one or more git repositories to clone at creation time:

- Choose from **saved repositories** (fleet-wide, managed in
  Settings → Repositories), or type a new SSH URL.
- Only **SSH URLs** are accepted (`git@host:org/repo.git` or
  `ssh://[user@]host[:port]/path`). HTTPS, HTTP, `git://`, and `file://`
  are rejected.
- An SSH deploy key credential must be attached (see
  [Credentials](#step-5-credentials)).
- With one repo, it clones into `/workspace` by default; the **Clone into
  a subdirectory** checkbox puts it in `/workspace/<repo-name>`. With two or
  more repos, each always gets its own `/workspace/<repo-name>` directory;
  the checkbox is only shown for a single repo. Repo directory names are
  derived from the repository URL and normalized to a safe path component.

![Repository picker dialog](images/new-instance-repo-picker.png)

Repositories are **create-only**. Adding a repo after creation is not
supported — the clone runs as a Helm pre-install hook on initial install
only.

## Step 3: Capabilities {#step-3-capabilities}

![Capabilities step](images/new-instance-capabilities.png)

For persistent agents, capabilities can be added, configured, and (except
agent-type built-ins) removed in edit mode. Task instances cannot be edited
after creation; create a replacement to change settings. The toolbox is
enabled by default; opencode's optional Terminal is pre-added for persistent
agents. Claude Code and Codex use ttyd as their built-in primary UI in
persistent mode; task mode has no agent TTY service. Other capabilities
start off unless added. Availability also depends on toolbox, role, cluster support, and catalog
settings; the table's editability column applies only to persistent agents.

| Capability | Modes | Requires toolbox | Can edit later? | What it adds |
|---|---|---|---|---|
| **Toolbox** | persistent, task | — | Yes | Adds `git`, `ssh`, compilers, `kubectl`, `helm`, `buildctl`, and `crane`. Keep it on for repository clones and tool-dependent capabilities; disabling limits tools but does not sandbox code. |
| **Terminal** | opencode: persistent; Claude/Codex: persistent only | No | opencode: yes; Claude/Codex built-in | Optional ttyd+tmux terminal for opencode. Claude/Codex use ttyd in persistent mode; task mode has no ttyd service, though the dashboard may list a TTY tab that cannot connect. Bash is a separate shell. |
| **Browser** | persistent, task | Yes | Yes | Chromium with CDP in both modes; persistent mode also has an embedded noVNC view and optional external URL. Task mode has no browser web UI, Service, or external URL; a Browser tab may still be listed while its Job runs but has no Service behind it. Chromium's own sandbox is disabled; see [Security notes](security.md). |
| **Browser (headless)** | persistent, task | Yes | Yes | Chromium sidecar for CDP only; no web UI. Mutually exclusive with Browser. |
| **code-server IDE** | persistent only | No | Yes, but enabling/disabling may fail | VS Code web IDE sharing the workspace, with a separate data PVC. Direct external access needs a host; toggling it can hit immutable StatefulSet volume-claim changes. |
| **Docker build (BuildKit)** | persistent, task | Yes | Yes | Adds buildkitd and a separate `hive-<id>-build` namespace/cache. The namespace enforces PSA `privileged` regardless of isolation mode; BuildKit's runtime isolation (rootless, Kata, or privileged) is configured separately. See [Security notes](security.md). |
| **Container registry** | persistent, task | Yes | Yes | Adds an in-cluster registry in `hive-<id>-registry`; the built-in registry is unauthenticated and intended as an internal push/pull target. NetworkPolicy limits rely on the cluster's CNI enforcing them. |
| **K8s Sandbox** | persistent, task | Yes | Yes | Adds `hive-<id>-sandbox` with scoped admin access, subject to role gating and fleet settings. The namespace is retained or deleted on instance removal according to its separate fleet delete policy. Not an absolute escape boundary. |
| **K8s Awareness** | persistent, task | No | Yes | Adds an informational skill only; no sidecar or Kubernetes API access. |

![Capability picker](images/new-instance-capability-picker.png)

### Terminal behavior {#terminal-behavior}

- **opencode**: the ttyd Terminal capability is optional and pre-added for
  persistent agents; task mode has no ttyd terminal. It can be toggled off
  on persistent agents.
- **Claude Code / Codex CLI**: ttyd is built in as their primary UI in
  persistent mode. Task mode runs the agent non-interactively and has no
  ttyd service, though the dashboard may list the TTY tab while its Job runs.
  The Terminal catalog entry is not offered for those agent types.

### Browser choice {#browser-choice}

Browser (full) provides a noVNC web UI visible on the agent page and,
optionally, an external URL. Browser (headless) provides CDP only, for
agent-driven web automation. They are mutually exclusive.

### Build and sandbox notes {#build-and-sandbox-notes}

Docker build and K8s Sandbox use separate namespaces; their Pod Security
Admission, quotas, and network policies depend on their configuration.
BuildKit isolation is fleet-configured as rootless, Kata, or privileged;
the build namespace's PSA level and security context vary accordingly.
K8s Sandbox defaults to PSA `restricted` but can be configured as
`baseline`.
See [The configurable harness](harness.md) and
[Security notes](security.md) for the full threat model, including
namespace isolation, known gaps, and the RBAC impact.

## Step 4: Skills {#step-4-skills}

![Skills step](images/new-instance-skills.png)

Skills are instructions the agent reads at startup. Two kinds:

- **Built-in skills** — come with capabilities (e.g. Browser skill tells
  the agent about CDP). Automatic and locked in this dialog. You can view
  each built-in `SKILL.md` with the eye icon.
  ![Skill viewer](images/new-instance-skill-view.png)
- **Library skills** — custom skills managed on the **Harness** → Skills
  page (admin only). Attach them here from the library picker.

Skill instructions can influence actions taken with existing permissions —
review custom skills before attaching them.

## Step 5: Credentials {#step-5-credentials}

![Credentials step](images/new-instance-credentials.png)

Persistent agents can attach SSH, environment, and Registry credentials
from the general Credentials library. Task instances can attach environment
credentials and use an SSH key for task-mode repository clones; they do not
show the Registry credential selector. The Credentials step's fields differ
by mode. These library credentials
are separate from instance-specific surface passwords:

| Kind | Purpose | Available in | Values write-only? |
|---|---|---|---|
| **SSH deploy key** | Clone repositories at creation | Persistent: select an attached credential; task: supply a task SSH key | Yes |
| **Environment secrets** | Key/value pairs in the agent's environment (e.g. `LLM_API_KEY`, `ANTHROPIC_API_KEY`, `GH_TOKEN`) | Persistent: attach env credentials; task: task env credentials | Yes |
| **Registry credentials** | Registry auth for Docker build; attached to the BuildKit capability | Persistent mode only | Yes |

General credential values are not shown back in the credential editor; the
Agents table's explicit surface-password copy actions are a separate,
on-demand read-back of instance access passwords. Editing a general
credential is replace-only: fields open empty with a "stored value hidden"
placeholder, and leaving one empty preserves its stored value. What you type
into the SSH key fields is shown as plain text; env values and registry
passwords are masked while typing.

Credentials can be **personal** (visible only to the owning user) or
**shared** (visible and attachable by any user). Sharing a credential
allows users who can attach it to use its value; an attached environment
secret is available to processes in the agent container. See
[Security notes](security.md) for the full credential model.

### LLM gateway credential names

With the built-in gateway wiring, attach an environment credential named
`LLM_API_KEY` for **opencode** and **Codex CLI**, or `ANTHROPIC_API_KEY`
for **Claude Code**. The value is whatever that gateway expects (often a
virtual key), not necessarily a general provider API key. Codex's generated
system config references `LLM_API_KEY`; its user config can override the
system defaults. Codex's direct-provider login/key environment can use
`CODEX_API_KEY`; that is separate from the generated gateway's `LLM_API_KEY`.
Custom opencode providers and other provider auth schemes may use different
configuration and are not provided automatically by these gateway fields.

## Step 6: Review

![Review step — summary with pod security level](images/new-instance-review.png)

The final step shows a summary of all choices, grouped by area, with
pod security level and reason. For persistent-agent edits, a pending changes
diff shows what will change.

The Create button is disabled until required fields are valid, with a red
explanation for any blocking issue. On persistent-agent edits, Save applies
the changes; missing credentials and skills show an explicit warning.
![Missing credential warning — credential no longer exists](images/edit-missing-reference.png)

## After creating

### Phases

A persistent instance moves through **Provisioning** (namespace and chart
setup, then pod startup) to **Running** when ready. Task instances instead
report task lifecycle phases such as **Running**, **Succeeded**, or **Failed**.
A persistent instance can become **Degraded** with a reason (for example,
a container crash-loop, image pull failure, or failed edit).
See the [UI guide](ui-guide.md#phase-badge) for all phases.

### Restart pending

Persistent agents use `OnDelete` update strategy. After saving an edit,
the healthy pod keeps running on the old revision, showing "Restart
pending" so you can choose when to restart. A pod that never became ready
may be replaced automatically after an edit. Task-mode updates apply through
the Job lifecycle and rerun behavior instead.

### Agent page tabs

- **TTY** — the embedded agent UI. Claude/Codex use ttyd; persistent
  opencode has ttyd only when its optional Terminal capability is enabled
  (opencode's web UI is not embedded). Task-mode agents run non-interactively
  without an agent TTY service; the dashboard may list a TTY tab while the
  task is running, but it has no ttyd session behind it.
- **Bash** — the embedded shell in the agent container, as UID 1000. It
  starts Bash when installed (for example, with the toolbox), otherwise `sh`.
- **Browser** — the embedded noVNC web UI in persistent mode when Browser
  is enabled. In task mode there is no browser web UI or Service; although
  the dashboard can list a Browser tab while the task runs, it has no
  noVNC page to show.
- **Status** — container logs, cluster events, and step progress.
- **Tasks** (persistent agents) — run detached tasks alongside the
  interactive session.
- **Output** (task mode) — live log while running; captured output
  after completion.
- **Workspace** (finished tasks) — open a temporary shell on the task's
  workspace volume.

### Copy password

The Agents table has explicit, surface-specific copy actions for externally
exposed surfaces. The server password is used by the opencode UI (username
`opencode`) and ttyd terminal (username `admin`); Browser has its own password
(username `admin`), and code-server has a separate password-only login.
Embedded surfaces use AgentHive's proxy and need no copy action. Task rows do
not show password copy actions. These instance surface passwords are distinct
from values in the general Credentials library.

### Save config, edit, delete

- **Save config** — available for running persistent agents. It stores a
  snapshot in AgentHive's saved-config storage. Claude/Codex snapshots include
  login and session history; opencode snapshots include config files, not its
  login/session state. Restoring creates a new config PVC populated from the
  snapshot; it does not stay linked to the saved snapshot. Editing the saved
  config later requires an explicit Save changes action in its file editor.
- **Edit** — opens the dialog for a persistent agent with create-only fields
  locked. Task instances cannot be edited.
- **Delete** — removes the instance and its namespace. With volume retention
  set to **Retain**, bound PVs backing config, data, workspace, and code-server
  data are marked `Retain` before deletion and remain `Released`; this does
  not retain BuildKit cache or registry volumes. Actual survival with the
  default **Delete** policy depends on the PV reclaim policy and provisioner.

## Edit mode

Persistent agents can be edited. Task instances cannot be edited after
creation; create a replacement instance to change their settings.

The persistent-agent edit dialog is the same as create, with these differences:

- **Name, agent type, mode, and storage class** are locked (create-only).
  Runtime class and volume retention can be changed; runtime-class changes
  roll the pod. Persistent-agent size fields can be submitted, but changing
  them can make the Helm update fail because StatefulSet claim templates are
  immutable; this edit path does not resize existing PVCs. Capability settings
  can generally be edited too, but toggling code-server can fail on immutable
  StatefulSet volume claims.
- Blue dots on changed tabs indicate pending changes.
- A **pending changes diff** shows what will change, with +/- badges
  for added/removed capabilities.
  ![Edit review diff](images/edit-review-diff.png)
- The Hive preview panel shows the current and pending state side by
  side.
- **Save** keeps the dialog open while the change is being applied,
  showing the step progress. If the apply fails, the dialog stays open
  with the form intact.

## Task mode specifics

Task mode has additional behavior beyond the create-only fields:

- **Task instructions** are required and create-only. On re-run, the
  instructions can be updated. All agent types run task commands
  non-interactively, without an agent TTY service.
- **No generated hostnames** — task instances never get public URLs.
  **Bash** can connect while the Job pod is running. Once finished, TTY,
  Bash, and Browser pod tabs cannot connect because the pod is no longer
  running.
- **Browser is CDP-only in task mode** — it runs as a sidecar for the agent
  to drive over CDP; there is no noVNC web UI, Service, or external browser
  URL. The dashboard may list a Browser tab, but there is no Service behind
  it. Requires Kubernetes ≥ 1.29 for native sidecar support.
- **Config and data volumes use `emptyDir`** (unless config is restored from
  a saved config, which uses a PVC). `emptyDir` lasts for the pod lifetime;
  it is removed when Kubernetes deletes the Job pod, not merely when the Job
  reports completion. AgentHive does not promise when a completed Job pod
  will be deleted.
- **Workspace survives** — the workspace PVC remains available for
  post-mortem inspection and reruns while the instance exists.
- **Re-run** — a finished task can be re-run with the same or updated
  instructions. The re-run creates a new Job reusing the same namespace.

## See also

- [UI guide](ui-guide.md) — full tour of the admin interface
- [External URLs](external-urls.md) — hostname model, domain settings, task-mode limitations
- [The configurable harness](harness.md) — per-instance environment, capabilities, and security boundaries
- [Security notes](security.md) — auth modes, RBAC, credential model
- [Storage](storage.md) — volume inventory, retention, and lifecycle
- [API reference](api/index.md) — REST API equivalents for all operations
