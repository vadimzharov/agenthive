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

A DNS-1123 label (lowercase letters, digits, hyphens). Used as the display
name and lookup key. **Cannot be changed after creation** — it is not present
in the update request.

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

### Mode

- **Persistent** — a StatefulSet that runs until you delete it. Has
  persistent volumes (config, data, workspace) and all available
  capabilities.
- **Task** — a one-shot Job that runs once and exits. Requires
  **Task instructions**. No generated public hostnames or interactive
  TTY/Bash tabs. Browser runs CDP-only with no external web UI; enabling
  it requires Kubernetes ≥ 1.29 for native sidecar support. Config and
  data use `emptyDir` volumes; workspace uses a PVC so you can inspect
  results or rerun the task. A restored config uses its own PVC.
  [The storage guide](storage.md) has details.

### LLM gateway

Where the agent sends LLM requests:

- **None** — the agent uses its own configuration (e.g. `opencode.json`
  providers, or Claude Code / Codex CLI environment variables).
- **Saved endpoint** — pick from LLM gateways pre-configured in
  Settings → LLM gateway endpoints. Auto-fills the Base URL and model
  list.
- **Custom URL** — type a Base URL and model list by hand.

The API key is never stored in the gateway endpoint itself. It reaches
each instance as an attached env credential — see the
[Credentials](#step-5-credentials) step below.

**LLM set default** (opencode only). When checked, the LiteLLM provider
becomes the default model provider in `opencode.json`. This is a
create-only setting — it cannot be toggled after creation.

### Runtime class

Optional. gVisor or Kata for stronger process isolation. Changeable
after creation — the pod rolls with the new class on the next update.

### Agent image

The container image the agent runs. Defaults depend on agent type
(opencode: `ghcr.io/anomalyco/opencode:latest`; Claude/Codex:
`node:22-alpine`). Can be changed after creation. Non-admin users may
have this field gated by [user-field-gating setting](api.md#user-field-gating).

### Agent tools (toolbox)

The `agent-tools` image adds `git`, `ssh`, `kubectl`, `helm`, `buildctl`,
`crane`, compilers, and other development tools. Enabled by default.

Two delivery modes are available:

- **Copy** — an init container copies the toolbox into the agent's filesystem. Works on any cluster.
- **Image volume** — mounts the toolbox image directly as a volume. Requires cluster support for image volumes.

When the toolbox is off, the agent can still chat and edit files, but
AgentHive rejects managed repository clones, attached SSH credentials,
and capabilities that depend on toolbox binaries. See
[The configurable harness](harness.md) for the full security model.

### Storage

Three volumes, sized independently:

| Volume | Purpose | Survives restart? |
|---|---|---|
| **Config** | Agent config files (e.g. `opencode.json`, Claude/Codex settings) | Persistent: PVC. Task: `emptyDir` (unless restoring a saved config) |
| **Data** | Persistent agent state | Persistent: PVC. Task: `emptyDir` |
| **Workspace** | Cloned repos, working files | Persistent: PVC. Task: PVC |

The StorageClass is **create-only** — Kubernetes does not allow changing
it on a running StatefulSet volume claim template. See
[Storage](storage.md) for retention behavior and the full volume
inventory.

### Volume retention

- **Delete** (default) — PVCs are deleted with the instance.
- **Retain** — PVs are kept after the namespace is deleted, in a
  `Released` state. See [Storage](storage.md) for the full lifecycle.

Changeable after creation, but only takes effect at delete time.

### Exposure

The public hostname for the agent's UI. Three options:

1. **Custom hostname** — type any valid hostname.
2. **Generate default hostname** — `hive-<id>-<suffix>.<domain>`, where
   the domain comes from Settings → Domain.
3. **No hostname** — the agent is only accessible through the embedded
   tabs on the agent page.

Task mode never gets generated hostnames. See
[External URLs](external-urls.md) for the full hostname model,
default-exposure settings, and conflict handling.

### Server password

A password that protects the agent's UI surfaces (opencode web UI, ttyd,
browser). If left blank, AgentHive generates one. Changeable after
creation.

### opencode.json (opencode only)

Custom `opencode.json` configuration. The editor shows which keys are
managed by AgentHive (e.g. `apiKey` always references `{env:LLM_API_KEY}`).
Managed keys are regenerated on each update; custom keys are merged in.

See the [API reference](api.md#instances) for merge rules.

### Restore from saved config

Start a new agent from a previously saved configuration snapshot. Only
available on create. Claude/Codex snapshots include login and session
history; opencode snapshots include config files only.

![Restore from saved config](images/new-instance-advanced.png)

## Step 2: Repositories

![Repositories step](images/new-instance-repositories.png)

Attach one or more git repositories to clone at creation time:

- Choose from **saved repositories** (fleet-wide, managed in
  Settings → Repositories), or type a new SSH URL.
- Only **SSH URLs** are accepted (`git@host:org/repo.git` or
  `ssh://[user@]host[:port]/path`). HTTPS, HTTP, `git://`, and `file://`
  are rejected.
- An SSH deploy key credential must be attached (see
  [Credentials](#step-5-credentials)).
- Single repo → cloned into `/workspace`. Multiple repos → each into
  `/workspace/<directory>` (controlled by the "clone into subdirectory"
  checkbox).

![Repository picker dialog](images/new-instance-repo-picker.png)

Repositories are **create-only**. Adding a repo after creation is not
supported — the clone runs as a Helm pre-install hook on initial install
only.

## Step 3: Capabilities

![Capabilities step](images/new-instance-capabilities.png)

Each capability is independently toggleable. The table below describes
every capability that can be enabled on an instance.

| Capability | Modes | Requires toolbox | What it adds |
|---|---|---|---|
| **Toolbox** | persistent, task | — | `git`, `ssh`, `kubectl`, `helm`, `buildctl`, compilers, etc. |
| **Terminal** | persistent, task | No | ttyd+tmux terminal. Built-in for Claude/Codex (cannot be removed). Optional for opencode. |
| **Browser** | persistent, task | Yes | Chromium sidecar with noVNC web UI. CDP at `127.0.0.1:9222`. Mutually exclusive with Browser (headless). |
| **Browser (headless)** | persistent, task | Yes | CDP only, no web UI. Mutually exclusive with Browser. |
| **code-server IDE** | persistent only | No | VS Code web IDE sharing the workspace PVC. Requires an external host. |
| **Docker build** | persistent, task | Yes | `buildkitd` in a separate `hive-<id>-build` namespace. Default isolation: rootless. |
| **Container registry** | persistent, task | Yes | `registry:2` in a separate `hive-<id>-registry` namespace. Unauthenticated push target. |
| **K8s Sandbox** | persistent, task | Yes | Admin access to `hive-<id>-sandbox`. Quota, auto-delete. Requires admin role by default. |
| **K8s Awareness** | persistent, task | No | Informational skill only. No sidecars, no API access. |

![Capability picker](images/new-instance-capability-picker.png)

### Terminal behavior

- **opencode**: terminal is optional. Pre-added for persistent agents. Can be toggled off.
- **Claude Code / Codex CLI**: terminal is the only UI. Cannot be removed. Shows a "built in" chip in the dialog.

### Browser choice

![Browser vs headless browser choice](images/create-browser-choice.png)

Browser (full) provides a noVNC web UI visible on the agent page and,
optionally, an external URL. Browser (headless) provides CDP only, for
agent-driven web automation.

### Build and sandbox notes

Docker build and K8s Sandbox run in separate namespaces with their own
Pod Security Admission, resource quotas, and network policies. Buildkit
runs at PSA `privileged` by default (required for rootless buildkitd's
Unconfined seccomp/AppArmor). K8s Sandbox runs at PSA `restricted`.
See [The configurable harness](harness.md) and
[Security notes](security.md) for the full threat model.

## Step 4: Skills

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

## Step 5: Credentials

![Credentials step](images/new-instance-credentials.png)

Three credential types, attached per instance:

| Kind | Purpose | Write-only? |
|---|---|---|
| **SSH deploy key** | Clone repositories at creation | Yes |
| **Environment secrets** | Key/value pairs in the agent's environment (e.g. `LLM_API_KEY`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GH_TOKEN`) | Yes |
| **Registry credentials** | Container registry login for Docker build | Yes |

Credential values are never returned from the API or shown in the UI.
Editing a credential is replace-only: secret fields are masked
placeholders; leaving one untouched preserves its stored value.

Credentials can be **personal** (visible only to the owning user) or
**shared** (visible and attachable by any user). Sharing a credential
discloses its value to every user who can attach it. See
[Security notes](security.md) for the full credential model.

### LLM API key

Each agent type expects a specific env credential name:

- **opencode**: `LLM_API_KEY` — used for any provider that LiteLLM or
  opencode's config references.
- **Claude Code**: `ANTHROPIC_API_KEY` — the Anthropic API key (or the
  proxy's virtual key when a gateway is configured).
- **Codex CLI**: `LLM_API_KEY` — the OpenAI-compatible API key for the
  gateway or direct provider.

The exact credential name depends on the provider and authentication
method — these are the defaults when using an LLM gateway endpoint.

## Step 6: Review

![Review step](images/new-instance-review.png)

The final step shows a summary of all choices, grouped by area, with
pod security level and reason. In edit mode, a pending changes diff
shows what will change.

The Create (or Save) button is disabled until all required fields are
valid, with a red explanation for any blocking issue. Missing
credentials and skills show an explicit warning.
![Missing credential warning](images/edit-missing-reference.png)

## After creating

### Phases

The instance moves through phases:

1. **Provisioning** — the namespace is created, the Helm chart is
   installed, and the pod starts (up to 5 minutes).
2. **Running** — the agent is ready.

If something goes wrong, the phase becomes **Degraded** with a reason
(e.g. a container crash-loop, image pull failure, or failed edit).
See the [UI guide](ui-guide.md#phase-badge) for all phases.

### Restart pending

Persistent agents use `OnDelete` update strategy. After saving an edit,
the healthy pod keeps running on the old revision, showing "Restart
pending" so you can choose when to restart. A stuck pod is replaced
automatically.

### Agent page tabs

- **TTY** — the embedded terminal (opencode web UI for opencode; ttyd
  for Claude/Codex).
- **Shell** — a raw `/bin/sh` session as UID 1000 (non-root).
- **Browser** — the noVNC web UI (when Browser capability is enabled).
- **Status** — container logs, cluster events, and step progress.
- **Tasks** (persistent agents) — run detached tasks alongside the
  interactive session.
- **Output** (task mode) — live log while running; captured output
  after completion.
- **Workspace** (finished tasks) — open a temporary shell on the task's
  workspace volume.

### Copy password

The agents table has surface-specific copy buttons for each password
(username `admin` for ttyd, `opencode` for opencode web UI).

### Save config, edit, delete

- **Save config** — creates a restorable snapshot. Claude/Codex
  snapshots include login and session history.
- **Edit** — opens the same dialog with create-only fields locked.
- **Delete** — removes the instance and its namespace. With
  `volumeRetentionPolicy: retain`, PVs are kept.

## Edit mode

The edit dialog is the same as create, with these differences:

- **Name, agent type, mode, and storage class** are locked (create-only).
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
  instructions can be updated.
- **No generated hostnames** — task instances never get public URLs.
- **Browser is headless-only** — the browser runs as a CDP sidecar for
  the agent, not a web UI.
- **Config and data volumes are ephemeral** — they use `emptyDir` and
  are discarded when the job completes (unless restoring a saved config).
- **Workspace survives** — the workspace PVC persists for post-mortem
  inspection.
- **Re-run** — a finished task can be re-run with the same or updated
  instructions. The re-run creates a new Job reusing the same namespace.

## See also

- [UI guide](ui-guide.md) — full tour of the admin interface
- [External URLs](external-urls.md) — hostname model, domain settings, task-mode limitations
- [The configurable harness](harness.md) — per-instance environment, capabilities, and security boundaries
- [Security notes](security.md) — auth modes, RBAC, credential model
- [Storage](storage.md) — volume inventory, retention, and lifecycle
- [API reference](api.md) — REST API equivalents for all operations
