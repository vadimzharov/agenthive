# Create and edit an agent

To create an agent, open **Agents**, click **New instance**, and choose which
agent to run, which repositories it works on, and which tools and credentials
it gets. Most settings have a sensible default: the only thing you must fill in
is a name, and for a task, its instructions.

This page follows the dialog step by step and explains every option, so you
can read the part you need and skip the rest. [Edit mode](#edit-mode) covers
changing an agent later.

**First time?** [Your first agent](../get-started/first-agent.md) is a shorter
walkthrough with one complete example.

## Before you start

If the agent will work on your code, add the repository and an SSH key for it
first. [Before you create an agent](index.md#before-you-create-an-agent) shows
what to set up, once, for all your agents.

There are two shortcuts that skip most of the dialog:

- **From template**: start from a saved setup and fill in only what it leaves
  open. See [Create an agent from a template](templates.md#create-an-agent-from-a-template).
- **From backup file**: bring back an agent from a backup. See
  [Create from a backup file](#create-from-a-backup-file).

## The create dialog

![New instance — Agent step](../images/new-instance.png)

**New instance** on the Agents page opens a six-step dialog (seven when
[Agent egress](../admin/network.md#agent-egress-presets) is **Restricted**). The header
shows the dialog title, the agent name field, and type and mode pills. The
tabs across the top move between the steps. A dot on a tab marks a blocking
error (red), a warning (amber) or, in edit mode, a pending change (blue).
The footer has a status line and **Cancel**, **Back**, **Next** and
**Create**. **Create** works from every step: with the defaults, every step
after Agent is optional. The [Hive preview](#hive-preview) on the right
shows the agent as you build it.

| Step | What you set |
|---|---|
| [1. Agent](#step-1-agent) | Name, agent type, mode, LLM gateway, a saved config to start from, and under **Advanced**: tags, runtime class, read-only root filesystem, node scheduling, agent image, storage, resources, volume retention, hostname, and opencode.json. |
| [2. Repositories](#step-2-repositories) | Repositories to clone, their branch and where they go. |
| [3. Capabilities](#step-3-capabilities) | The toolbox and capabilities such as Browser, Docker build and Container registry. |
| [4. Skills](#step-4-skills) | Built-in skills that come with capabilities, plus custom skills you add. |
| [5. Credentials](#step-5-credentials) | SSH deploy keys, environment credentials, plain environment variables and files. |
| [Network](#network-step) | Only when Agent egress is **Restricted**: the egress presets this agent uses, and the build egress with Docker build. |
| [6. Review](#step-6-review) | A summary, the Pod Security level, and in edit mode the pending changes. |

In a multi-user install, an admin may have locked some fields for
non-admin users; see
[Field gating](../admin/users-and-access.md#field-gating-for-non-admin-users).

## Step 1: Agent

The Agent step has the agent type and mode tiles, the LLM gateway
selector, **Start from a saved config**, and a collapsed **Advanced**
section. Its footer reads "Ready: every remaining step is optional."

![Advanced expanded: Runtime class, Agent image, Storage](../images/new-instance-advanced.png)

### Name

Lowercase letters, digits and hyphens, up to 63 characters.
Used as the display name and lookup key. **Can't be changed after
creation.**

Each agent gets its own Kubernetes namespace, `hive-<id>`, where the ID is
a random 12-character string chosen by AgentHive. The agent's name is never
used as a Kubernetes object name.

### Tags {#tags}

In **Advanced**, use **Tags** to group agents for filtering in the Agents
table and Hive view. Enter plain tags such as `experimental` or key/value
tags such as `team:payments`. Separate tags with commas or new lines. Tags
are saved in lowercase. Each key and value can contain 1–63 lowercase
letters, digits, `.`, `_` or `-`, and must start and end with a letter or
digit. An agent can have at most 20 tags, and only one tag per key; for
example, `team:payments` and `team:search` cannot both be on the same agent.
Repeated copies of the same tag are collapsed.

The keys `type`, `mode`, `owner`, `cap`, `parent` and `toolbox` are reserved
for AgentHive's system tags. A reserved key produces `tag key "<key>" is
reserved`; invalid syntax produces an error explaining the allowed format,
and too many tags produces `tags must contain at most 20 entries`.

Saving a change to tags alone updates the agent's metadata. It does not
restart the agent or create a new Helm revision. See [how tags appear and
filter agents](agents.md#tags-and-filters).

### Agent type

The picker shows tiles for the built-in agent definitions (opencode, Claude
Code, Codex CLI, pi). Each tile displays its icon, display name, summary
and hint. When custom agent definitions exist that support the selected
mode, a **More (N)** tile appears at the end. Clicking it opens a pop-up
with one entry per custom definition, showing its icon, display name,
summary and hint. The pop-up has a search box that filters as you type and
supports keyboard navigation: **↑**/**↓** move between entries, **Enter**
selects, **Esc** closes and returns focus to the tile. Once a custom agent
is chosen, the tile shows its display name with a down-arrow indicator.

The picker only shows definitions whose `modes` include the currently
selected mode. If switching mode makes your current selection unsupported,
the agent is changed automatically to the first supported built-in (or
cleared if none remain), with a notice explaining the change.

![The Create dialog's More pop-up lists custom agent definitions](../images/agent-picker-more-popup.png)

The built-in definitions are listed below. Administrators can add more; see
[Create your own agent](../admin/create-your-own-agent.md). Each definition
sets its own interface, config files and installation method.

| Type | UI | Config file | Installation |
|---|---|---|---|
| **opencode** | Web UI + optional terminal | `opencode.json` | Container image |
| **Claude Code** | Terminal only | `.claude/commands` / settings | Pinned npm package |
| **Codex CLI** | Terminal only | `.codex/config.toml` | Pinned npm package |
| **pi** | Terminal only | `~/.pi/agent/models.json`, `settings.json`, `auth.json` and sessions | Pinned npm package |

Under **Advanced → Agent image**, image-based definitions allow an admin to
override the repository and tag. npm-based definitions show their pinned
package and version as read-only; the version is managed in the definition.

The agent type **can't be changed after creation**; the edit dialog shows
it locked, "set at creation". An agent created from a custom definition
shows that definition in the **More** tile, locked, with the pop-up
disabled. If the definition was deleted, the raw agent type name is shown.

The built-in definitions above describe their own interface and saved config
format. For custom definitions, those behaviors come from the definition's
commands, paths and `saveConfig` settings; see the
[AgentDefinition field reference](../reference/agent-definition.md).

### Mode {#mode}

- **Persistent**: a Kubernetes StatefulSet that runs until you stop or delete it, with
  persistent config, data and workspace volumes. You work with it in its
  terminal, and can queue [tasks](tasks.md#tasks-on-persistent-agents) on
  it.
- **Task**: a one-shot Kubernetes Job that runs your **Task instructions** to
  completion, for example `Run the test suite and summarize failures.` It
  runs non-interactively, gets no public hostnames, and can't be edited
  after creation, only re-run. See
  [How a task agent differs](tasks.md#how-a-task-agent-differs).

Which capabilities are available can depend on the mode, the toolbox, your
role, cluster features and fleet settings.

### LLM gateway {#llm-gateway}

Set a Base URL and model list to use an OpenAI- or Anthropic-compatible
gateway. Pick a saved endpoint from **Settings → Agent defaults → LLM gateway endpoints**
(which fills these fields), or type a custom URL. The values are copied
into the agent; later edits to the saved endpoint don't change existing
agents. Choose **None** to use the agent's own provider configuration.

The endpoint stores its Base URL and models, not a key. For the built-in
gateway wiring, attach an environment credential named `LLM_API_KEY` for
opencode, Codex and pi, or `ANTHROPIC_API_KEY` for Claude. Its value must
match the gateway's configured authentication. For pi, AgentHive generates
`models.json` and seeds `settings.json` with the selected default provider
and model. These files, `/login` credentials in `auth.json`, and pi sessions
are included in Save config. Provider logins made with `/login` do not need
an entry in the generated `models.json`. A later gateway change does not
change pi's default model; choose a different model with `/model` in the
terminal. pi tasks use print mode and plain text output; Continue passes the
same pi session ID (the combined print-mode behavior is pending live
verification). AgentHive doesn't configure other gateway auth schemes: use
the agent's own provider configuration or login flow when the gateway expects
different headers or credentials. See [LLM gateway credential names](#llm-gateway-credential-names).

**Make this the default model** (opencode only): when you select a saved
LLM endpoint for a new agent, this is checked by default. The endpoint's
first model becomes the default for new sessions. You can clear the box;
the choice is set at creation and can't be changed later here. The box is
hidden when **LLM gateway** is **None**. If you set a `model` in
`opencode.json`, that value takes precedence.

### Restore from saved config

**Start from a saved config** starts the new agent from a compatible
[saved config](credentials.md#saved-configs), as declared by the selected
agent definition. Admins see the owner beside configs that belong to other
users. The snapshot is copied once, into the new agent's config volume; it
doesn't stay linked to the saved config. Task re-runs reuse that volume
rather than restoring again.

What carries over depends on the agent type:

- **Claude Code, Codex and pi** snapshots include the login and session
  history. A saved login can be stale if it expired or was rotated after
  the snapshot; save a fresh config when needed. For Claude, an attached
  `ANTHROPIC_API_KEY` takes precedence over the restored subscription
  login. For Codex, the restored `config.toml` overrides the agent's model
  and provider settings.
- **opencode** snapshots restore provider configuration files only, without
  the login or session history. For a task, attach the provider's
  environment credential or use another non-interactive way to
  authenticate.

opencode details:

- A saved config that contains `opencode.json` replaces the seed file in
  the new agent's config volume. Saved configs created before this change
  may not include that file.
- In the tested opencode 1.19.6 configuration, a restored or user-created
  `opencode.jsonc` in the same directory overrides the seeded global
  `opencode.json`. Other configuration sources may also affect the
  effective values, and precedence can vary with the opencode version.
- To look for conflicts, open a terminal in the opencode container and run
  `opencode debug config`, in versions that support it. Treat its output as
  sensitive: it may contain credentials or API keys.
- To fix a conflicting `opencode.jsonc`, back it up, edit it in the agent's
  config directory, then save a new config (saving captures the agent's
  current state; it doesn't update an existing snapshot).
- Workspace-level `.opencode` directories aren't part of saved configs.

### Runtime class {#runtime-class}

Optional, under **Advanced**. A runtime class picks the container runtime
that runs the agent's pod. By default a pod runs under the cluster's
normal runtime (usually runc): its containers share the node's Linux
kernel, separated from other pods only by kernel features such as
namespaces. A sandboxed runtime puts a stronger wall between the agent and
the node:

- **gVisor** runs the pod on its own user-space kernel, so the agent's
  system calls never reach the node's kernel directly.
- **Kata Containers** runs the pod inside a lightweight virtual machine
  with its own kernel.

Both cost some performance. One agent image works under every runtime, so
you don't need special images.

**Runtime classes come from your Kubernetes cluster, not from
AgentHive.** A cluster administrator has to install the runtime (gVisor or
Kata Containers) on the nodes and create a Kubernetes RuntimeClass object
for it. AgentHive reads the list of RuntimeClass objects from the cluster
and offers exactly those in the dropdown. If none are configured, the
dropdown shows only the cluster default, and there's nothing else to
pick.

You can change the runtime class after creation; the agent shows
**Restart pending**, and the change applies when it restarts. An edit
can't clear an existing class back to the cluster default. Non-admin users
may be limited to a list an admin allows; see
[field gating](../admin/users-and-access.md#field-gating-for-non-admin-users).
A sandboxed runtime makes escaping to the node much harder, but it isn't
the whole story: network access and the credentials you attach still
matter. See the [security model](../concepts/security-model.md).

### Read-only root filesystem {#read-only-root-filesystem}

**Read-only root filesystem**, also under **Advanced**, is off by default.
When enabled, the agent container can write only to mounted storage such as
the workspace, home directory, `/tmp` and caches. Tools that install files
elsewhere, such as global package installs, may fail. Changing it on an
existing persistent agent shows **Restart pending**; task agents use the
setting on their next run.

### Node selector and tolerations {#node-scheduling}

Under **Advanced**, **Node selector** matches the agent's pods to nodes with
specific labels. **Tolerations** let the pods run on nodes whose taints would
otherwise keep them out. An administrator must enable **Allow node selectors
and tolerations on agents** on the Settings page before these fields appear.
See [Settings](../admin/settings.md#node-scheduling).

For example, an administrator can reserve a node pool for agents by labeling
its nodes `workload.example.com/pool=agents` and adding the taint
`workload.example.com/pool=agents:NoSchedule`. Set the same label and value
in **Node selector**, then add a toleration with key
`workload.example.com/pool`, operator **Equal**, value `agents`, and effect
**NoSchedule**. The selector chooses that pool; the toleration permits the
agent's pods onto its tainted nodes.

Changes apply on the agent's next edit or update. Turning the setting off
doesn't stop running agents; agents with these values show **Update
available** until updated. The update clears both fields from the agent.

![The create dialog with a node selector and NoSchedule toleration filled in](../images/create-node-scheduling.png)

### Agent image {#agent-image}

Under **Advanced**: the container image the agent's main container runs.
Its default comes from the agent definition. If you leave the image empty,
the agent follows that definition's image; an image you set explicitly is
kept. Image-based definitions let you edit the image. For npm-installed CLI
definitions, the package and version are read-only here; only the install
base image can be changed.

- **opencode**: the image pinned in the definition, which includes the
  `opencode` program.
- **Claude Code, Codex and pi**: their CLIs are installed from npm packages
  pinned in the definition (including package integrity) by an init
  container. They are stored in `agent-cli/` on the agent's data volume.
  Administrators can pin a different CLI version on Harness → **Agents**.

The built-in npm definitions use a Node.js Alpine image as their install
base image. If you change that base image, choose one that includes Node.js
and npm.

You can change the image after creation. Non-admin users may have to use
the default; see
[field gating](../admin/users-and-access.md#field-gating-for-non-admin-users).
The toolbox image isn't set here but on the
[Toolbox](#agent-tools-toolbox) row of the Capabilities step.

### Storage {#storage}

Under **Advanced → Storage**: the sizes of the agent's three volumes.
Empty fields use the fleet's defaults from the Settings page.
"Persistent" below means a persistent volume (a Kubernetes PVC): it keeps
its files when the agent restarts. "Temporary" means it's gone once the
agent's pod is removed.

| Volume | Holds | Persistent agent | Task agent |
|---|---|---|---|
| **Config** | Agent config files and login state | Persistent | Temporary, unless restored from a saved config (then persistent) |
| **Data** | Agent data and state, including uploads | Persistent | Temporary |
| **Workspace** | Cloned repositories and working files | Persistent | Persistent by default, or temporary (see below) |

**Temporary workspace** (task agents only): under **Advanced** in the
create dialog's first step, choose
**Temporary workspace** instead of **Keep workspace** to store the workspace
in a temporary directory on the node. It's faster to start, uses no storage
quota, and is deleted when the task ends. You lose the Workspace tab after
the task finishes, can't use volume retention, and a re-run clones fresh.
Webhook-triggered tasks use a temporary workspace by default unless the
target template chooses **Keep workspace**. See
[Storage](../reference/storage.md#temporary-workspace-for-tasks) for details.

When **Temporary workspace** is chosen, the workspace size field uses the
**Temporary workspace** fleet default (set in **Settings → Storage → Default volume
sizes**) instead of the 40Gi persistent workspace default. **Volume retention**
is disabled for temporary workspaces.

Sizes are set at creation. In the edit dialog, persistent agent volumes can
grow but can't shrink. The code-server IDE volume size is set in
**Capabilities → code-server IDE → Configure** and follows the same rules.
Growing needs a StorageClass (the kind of disk the cluster provides) that
allows volume expansion; AgentHive checks this before
saving. See
[Storage](../reference/storage.md)
for the full volume inventory.

**Resize volumes:** in **Edit → Agent → Advanced → Storage**, increase one
or more sizes and save. Some storage systems finish expanding only after the
agent restarts; in that case the agent shows **Restart pending** with the
reason **Volume resize finishes on restart**. Task agent sizes can't be
changed after creation.

![Edit → Agent → Advanced → Storage, with all three volume sizes editable](../images/edit-storage.png)

### Resources {#resources}

![The Resources part of Advanced, with a memory request above the limit](../images/new-instance-resources.png)

Under **Advanced → Resources**, set a CPU request, memory request, CPU limit
and memory limit for the agent's main container. A request tells Kubernetes what amount
to plan for when choosing a node for the agent. The memory limit caps how much
memory the agent can use; exceeding it can cause the container to be stopped.
All [terminal tabs](agent-page.md#terminal-tabs) on the agent page run in
this container and share the limit.

Leave a field empty to follow the fleet default and then the definition's
resource value. The placeholder shows the effective value and whether it comes
from fleet settings or the definition. Admins can change fleet values for each
built-in or custom definition in **Settings → Agent defaults → Agent resources**. Existing
agents keep their saved resource values until those fields are cleared. The
memory request can't be higher than the memory limit; when set, the CPU request
can't be higher than the CPU limit. A namespace
quota can still prevent an agent from starting; check **Harness → Namespace
defaults** if it can't be scheduled.

When you change these values for an existing agent, it shows **Restart
pending**. Restart the agent to apply the new resources.

### Volume retention {#volume-retention}

![Volume retention selector in the Storage part of Advanced](../images/volume-retention.png)

**Volume retention**, under **Advanced → Storage**, decides what AgentHive
does with the agent's volumes when you delete it:

- **Delete** (the default): the volumes go with the agent. Strictly, what
  happens to the underlying disks is up to the cluster's storage settings
  (the reclaim policy), which AgentHive leaves alone; usually they're
  deleted. The delete confirmation describes the delete as permanent.
- **Retain**: AgentHive tells Kubernetes to keep the disks behind the
  config, data, workspace and code-server volumes (it sets their reclaim
  policy to `Retain`). They stay in the cluster, unattached, after the
  agent is gone. BuildKit cache and registry volumes are not included.

![Delete confirmation for an agent with Retain](../images/volume-retention-delete.png)

You can change it with **Edit** at any time, without a restart, for example
to switch an agent to **Retain** just before deleting it. The Kubernetes
sandbox's own volumes follow the sandbox auto-delete setting on the Harness
page instead.

The UI doesn't list or restore retained volumes. Find them with
`kubectl get pv -l agenthive.io/instance=<name>`; see
[Retained volumes](https://github.com/vadimzharov/agenthive/blob/main/docs/architecture.md#retained-volumes)
for recovering and deleting them.

### Hostnames {#hostnames}

![Generate default hostname ticked in the Exposure part of Advanced](../images/create-hostname.png)

A persistent agent's main UI can have its own public hostname: opencode's
web UI, or a terminal agent's terminal (Claude Code, Codex or pi). opencode's web UI hostname is
under **Advanced → Exposure**; for terminal agents it's the TTY
option in the Terminal capability's **Configure**. Browser, code-server and opencode's
optional terminal set theirs in the capability's **Configure** on the
Capabilities step: tick its option (e.g. **Web UI** on the Browser), then
type a **Host** or leave it empty for the default.

For each of them you can:

1. type a **custom hostname**;
2. tick **Generate default hostname** for `hive-<id>-<suffix>.<domain>`,
   with the domain from **Settings → Hostnames and routing → Domain**: `hive-<id>-ui` for opencode's
   web UI, `hive-<id>-tty` for a terminal, `hive-<id>-browser` and
   `hive-<id>-code`. The dialog shows `<id>` in place of the ID, which is
   assigned when you click **Create**;
3. leave it empty, for **no hostname**. The dashboard's embedded terminal,
   Bash and Browser tabs still work; opencode's web UI itself isn't
   embedded.

By default a new agent gets **no** public hostname. If an admin turned on
**Give new agents a public hostname by default** in Settings, an untouched
field gets the default instead, and **Use default** goes back to it after
you type. Without a domain in Settings, there's no default. Task agents
never get a hostname.

**Hostname conflicts:** if a hostname you type collides with an existing
Ingress or HTTPRoute on the cluster (including one from another AgentHive
agent), the dialog shows an amber warning listing the conflict. It doesn't
block you ("Save anyway" or "Create anyway"), but traffic to that hostname
may reach the wrong agent. The same check catches two parts of one agent
with the same hostname. After deployment, conflicting agents show
**Degraded** with the conflict on the Status tab.

[External URLs](external-urls.md) explains the hostname model in full.

### Passwords

The server password protects opencode's web UI and its optional terminal;
for terminal agents it protects their terminal. If you leave it
blank, AgentHive generates one. Browser and code-server have their own
passwords. These passwords are separate from your
[credentials](credentials.md), and can be changed after creation.

The Agents table's **Copy … password** buttons fetch them on demand for
anything with a public URL; the dashboard's embedded tabs need no
password. Passwords are a convenience, not internet-grade authentication:
put a real authenticating proxy in front of anything on a public URL. See
[External URLs](external-urls.md#sign-in-to-an-external-url) and the
[security model](../concepts/security-model.md).

### opencode.json (opencode only) {#opencode-json}

Under **Advanced**, on create and edit. On **Create**, set the file and
optional LLM gateway values that AgentHive uses to seed it. On **Edit**,
the file and LLM endpoint/model values are read-only: they were set at
creation, and the agent owns the file now. The editor shows the stored
seed. To change the live file, open the agent's TTY and edit
`~/.config/opencode/opencode.json`; those edits survive restarts.
Alternatively, use **Restart agent** on the agent page to restart only
the opencode process without replacing the pod — your terminal session is
preserved. The create-time LLM endpoint and model values are also shown read-only.

If you create a file that OpenCode cannot use, for example a model
`limit` without `output`, the agent may fail to start and its log names
the bad key.

## Step 2: Repositories {#step-2-repositories}

![Add repositories picker](../images/new-instance-repo-picker.png)

Add the git repositories to clone when the agent is created. **Add
repositories** opens a picker with your saved
[repositories](credentials.md#repositories), with search and
All/Mine/Shared chips, and **Add by SSH URL** for a repository used by this
agent only (it isn't saved to the Repositories page).

![One repository added](../images/new-instance-repositories.png)

- Only **SSH URLs** are accepted (`git@host:org/repo.git` or
  `ssh://[user@]host[:port]/path`). HTTPS, HTTP, `git://` and `file://` are
  rejected.
- Each repository has a branch field and shows where it clones to.
- With one repository, it clones into `/workspace`; tick **Clone into a
  subdirectory** to put it in `/workspace/<repo-name>`, with a preview of
  the files "Inside the agent". With two or more, each always gets its own
  `/workspace/<repo-name>`. Directory names come from the repository URL,
  made safe as a path.
- The agent needs an SSH deploy key with read access to the repository
  (write access if it should push). An amber callout reminds you, with a
  "Pick one in Credentials →" link to [Step 5](#step-5-credentials).

Repositories **can't be added after creation**: the clone runs once, when
the agent is installed.

## Step 3: Capabilities {#step-3-capabilities}

![Add a capability picker](../images/new-instance-capability-picker.png)

**Add a capability** opens a picker with search, category chips (All /
Build & ship / Dev tools / Kubernetes / Orchestration), and rows with Core/Extension and
Builtin chips and an **Add** button.

![Added · 3 capabilities](../images/new-instance-capabilities.png)

Each added capability has **View**, **Configure** and **Remove** buttons,
image information, and chips such as **NEEDS TOOLBOX** and **+ SKILL**. The
toolbox is on by default. opencode's optional Terminal is pre-added for
persistent agents; definitions with a built-in terminal (Claude Code, Codex
and pi) show a "built in" chip and can't be removed, and its **Configure** sets
the terminal's external URL. Newly added capabilities initialize their
settings from their definition. For example, code-server's IDE URL starts
selected when Settings has a default domain; you can clear it before saving.
Its **IDE volume size** setting is empty by default (5 Gi for a new agent; an
existing volume keeps its size) and can be set larger in **Configure**. AgentHive checks that an edit will not shrink the existing volume
and that its storage class allows expansion before saving.
Existing capabilities keep their saved values when you edit an agent or
customize a template.
On a persistent agent you can add, configure and remove capabilities later
with **Edit**.

| Capability | Modes | Requires toolbox | Can edit later? |
|---|---|---|---|
| **Toolbox** | persistent, task | — | Yes |
| **Terminal** | opencode: persistent; Claude/Codex: built in, persistent only | No | opencode: yes; Claude/Codex: built in |
| **Browser** | persistent, task | Yes | Yes |
| **Browser (headless)** | persistent, task | Yes | Yes |
| **code-server IDE** | persistent only | No | Yes |
| **Web share** | persistent only | No | Yes |
| **Docker build (BuildKit)** | persistent, task | Yes | Yes |
| **Container registry** | persistent, task | Yes | Yes |
| **Kubernetes sandbox** | persistent, task | Yes | Yes |
| **Kubernetes awareness** | persistent, task | No | Yes |
| **AgentHive access** | persistent, task | Yes | Yes |

See the [Capabilities](capabilities/index.md) section for what each one does, how
to configure it, its prerequisites, and security implications.

![The capability picker with AgentHive access under Orchestration](../images/access-capability-picker.png)

![AgentHive access added, with its Max concurrent children setting](../images/access-capability-settings.png)

The Hive preview shows a hex for each capability (TOOLS, WEB, REG, …) and
the Pod Security level the agent's namespace will get. Each capability hex
uses its Hive label from Settings; Web share uses **SHARE** by default.

### Agent tools (toolbox) {#agent-tools-toolbox}

![Toolbox removed — capabilities in red, Create disabled](../images/toolbox-off.png)

Every agent runs from the **agent runtime**, the small image that starts
the pod, its terminal and the agent CLI. The **Toolbox** capability adds
the agent-tools image on top: `git`, `ssh`, compilers, package managers,
`kubectl`, `helm`, `buildctl`, `crane` and the rest. It's on by default.
Its **Configure** picks the toolbox image (from the images an admin set up
on the [Harness page](../admin/harness-page.md#toolbox)) and how it's
delivered:

- **Copy**: the toolbox is copied into the agent's pod when it starts.
  Works on any cluster.
- **Image volume**: mounts the toolbox image directly as a volume. Needs
  cluster support for image volumes.

The image picker shows each entry's description and, when declared, its
**Includes** command list. If an added capability needs a command the chosen
image does not provide, the capability is disabled with a reason such as
"Needs buildctl; the Minimal toolbox image does not include them." Choose an
image that includes the command, or remove that capability.

Remove it for an agent that should only chat and edit files in
`/workspace`. Without the toolbox, AgentHive rejects repository clones,
attached SSH credentials, and capabilities that need toolbox binaries:
those capabilities (Browser, Container registry, …) turn red with "Needs
the toolbox, which is removed", the Capabilities tab gets a red dot, the
Hive preview shows red hexes, and **Create** is disabled with "Fix
Capabilities to create." code-server, Kubernetes awareness and opencode's
terminal work either way. Removing the toolbox limits the tools; it doesn't
sandbox the agent. See [The harness](../concepts/harness.md) for the full
security model.

You can turn the toolbox on or off later with **Edit**. The agent shows
**Restart pending**, and the change applies when you restart it.

### Terminal behavior {#terminal-behavior}

- **opencode**: the Terminal capability is optional and
  pre-added for persistent agents, and can be removed. Task agents have no
  terminal.
- **Claude Code, Codex CLI and pi**: the terminal is built in as their main UI in
  persistent mode. Task agents run non-interactively with no terminal,
  though the page may list a TTY tab while the task runs. The Terminal
  catalog entry isn't offered for these agent types.

The **Bash** tab is separate from the Terminal capability and works for
every agent; see [Work with an agent](agent-page.md#bash).

### Browser choice {#browser-choice}

![Capabilities step with the Browser added (Web UI off); Browser (headless) is in the Add capability picker](../images/create-browser-choice.png)

For persistent agents:

The agent controls either browser from code, through the Chrome DevTools
Protocol (CDP).

- **Browser** runs a full Chromium desktop, shown on the agent page's
  Browser tab and optionally on its own public hostname (its **Web UI**
  option).
- **Browser (headless)** is for the agent only, with no desktop: the Browser tab is
  hidden and there's no public URL. It comes with a `browser-headless`
  skill (with `cdpshot.mjs`) for agents that only need to drive a browser
  from code.

Adding one removes the other. In task mode both are for the agent only; see
[How a task agent differs](tasks.md#how-a-task-agent-differs).

### Build and sandbox notes {#build-and-sandbox-notes}

Docker build and K8s Sandbox use separate namespaces; their Pod Security
levels, quotas, and network policies depend on their configuration. Workloads
you deploy in the K8s Sandbox do not affect the agent's status.
BuildKit isolation is set fleet-wide as rootless, Kata or privileged (see
[Docker build isolation](../admin/harness-page.md#buildkit-isolation)); the
build namespace's security context varies accordingly. K8s Sandbox defaults
to the `restricted` Pod Security level but can be configured as
`baseline`. See
[The harness](../concepts/harness.md) and the
[security model](../concepts/security-model.md) for the full threat model, including
namespace isolation, known gaps, and the RBAC impact.

## Step 4: Skills {#step-4-skills}

![Skills step with two skills from the library added](../images/new-instance-skills.png)

Skills are instructions the agent reads at startup. There are two kinds:

- **Built-in skills** come with capabilities ("WITH BROWSER", "WITH
  CONTAINER REGISTRY"), for example the Browser skill that tells the agent
  how to control the browser. They come and go with their capability and are locked
  here ("automatic"). **View** opens a read-only viewer with the SKILL.md
  and where it's mounted, for example `~/.agents/skills/browser/SKILL.md`.
- **Custom skills** are managed by admins on
  [Harness → Skills](../admin/harness-page.md#skills). **Add skill** opens
  the library picker.

![The skill viewer, showing a skill exactly as the agent gets it](../images/new-instance-skill-view.png)

Skill instructions can influence what the agent does with the permissions
it has: review custom skills before attaching them.

## Step 5: Credentials {#step-5-credentials}

![Credentials step — SSH deploy key and env secrets](../images/new-instance-credentials.png)

Attach [credentials](credentials.md) from your library:

| Kind | Purpose | Where |
|---|---|---|
| **SSH deploy key** | Clone (and push) repositories. The selector shows "NEEDED TO CLONE YOUR REPOSITORIES" when you added any. | This step |
| **Environment secrets** | Variables in the agent's environment, e.g. `LLM_API_KEY`, `ANTHROPIC_API_KEY`, `GH_TOKEN`. **Add env secret** attaches another. | This step |
| **Files** | Up to five files, mounted read-only at `/etc/agenthive/files/<file name>`. Use **Add file** to search and filter your files by All, Mine or Shared. If a file credential has an environment variable, its value is the file's path. | This step |
| **Registry credentials** | Registry logins for Docker build pushes (persistent agents). | Capabilities → Docker build → **Configure** |

Values are write-only: the dialog shows names, never values. An attached
environment secret is available to every process in the agent's container.

In a multi-user installation, administrators see credentials they can attach:
their own, shared, and unowned credentials. When editing another user's
agent, credentials already attached to that agent also remain in the pickers,
so an administrator can remove and re-add one before saving. Other users'
personal credentials are not offered.

### Environment variables

![Two environment variables in the Credentials step](../images/new-instance-env-vars.png)

Use custom environment variables for non-secret settings such as `LOG_LEVEL`.
They are visible to anyone who can see the agent, so put secrets in an
environment credential instead. Add up to 10 variables; their order is kept.
Values such as `$(VAR)` are passed literally and are not expanded. Names set
by AgentHive itself, such as `HOME` and `PATH`, are reserved. Changing these
variables on a persistent agent shows **Restart pending**; restart the agent
to apply them.

When **creating** an agent, you can switch from the per-variable **Fields**
view to **Bulk** mode. Bulk mode shows a text area where you enter one
`KEY=VALUE` per line. Blank lines and lines starting with `#` (comments)
are ignored. An optional leading `export ` is stripped. The first `=`
splits the key from the value; later `=` characters belong to the value.
Values wrapped in matching single or double quotes have the quotes removed.
Switching back to Fields parses the text into rows without losing anything.

See the [agent environment reference](../reference/agent-environment.md) for
the environment variables AgentHive manages, including reserved names.

### Files

![A file credential attached in the Credentials step](../images/new-instance-files.png)

Attach up to five file credentials when tools need files such as a kubeconfig.
Select **Add file** to search by credential name, file name, environment
variable or description, and filter the list to **All**, **Mine** or
**Shared**. Each row shows the credential name, file name, environment
variable and description. The files are available read-only at
`/etc/agenthive/files/<file name>` in the agent's containers. If you set an
environment variable on a credential, AgentHive sets it to that path (for
example, `KUBECONFIG`).

**Kubernetes sandbox:** if you set `KUBECONFIG`, tools such as `kubectl` use
that file instead of the sandbox service account. Remove `KUBECONFIG` when
you want those tools to use the sandbox account.

### LLM gateway credential names

With the built-in gateway wiring, attach an environment credential named
`LLM_API_KEY` for **opencode**, **Codex CLI** and **pi**, or `ANTHROPIC_API_KEY`
for **Claude Code**. The value is whatever that gateway expects (often a
virtual key), not necessarily a provider API key. Codex's generated system
config references `LLM_API_KEY`; its user config can override the system
defaults. For Codex with an OpenAI key directly, use `CODEX_API_KEY`
instead. Custom opencode providers and other auth schemes may need their
own configuration, which these gateway fields don't provide.

## Network step {#network-step}

![The Network step under Restricted egress: egress presets with rule summaries, the Always allowed box, and Build egress with Internet only preselected](../images/new-instance-network.png)

The **Network** step appears between Credentials and Review only when an
admin has switched **Agent egress** to **Restricted** on the
[Network page](../admin/network.md#agent-egress-presets). Under **Open**
agents can connect anywhere the cluster allows, so there is nothing to
choose.

- **Egress presets** lists the presets your admin defined, each with a
  summary of its rules. Tick the ones this agent needs. **Required**
  presets are always on and can't be cleared; **Default** presets start
  ticked on a new agent.
- **Always allowed** lists what the agent gets regardless of presets: DNS,
  its own namespace, and the internal connections of its capabilities
  (for example the Kubernetes API server for Kubernetes sandbox).
- **Build egress** appears when Docker build is added. It sets what
  `RUN` steps and base-image downloads in the build namespace may reach,
  starting from the fleet default (normally **Internet only**). Owners can
  change it only if the admin allows it; see
  [Docker build](capabilities/docker-build.md#build-egress).
- With **AgentHive access**, **Egress presets children may use** limits
  the presets of the agents this one creates; see
  [AgentHive access](capabilities/agenthive-access.md#egress-presets-for-children).

Preset changes on an existing agent apply live: saving a network-only
change doesn't restart the agent.

## Step 6: Review

![Review step — one row per area](../images/new-instance-review.png)

The last step shows one row per area, with **Edit →** to jump back to it,
and the Pod Security level the agent's namespace will get and why. In edit
mode it also lists the **Pending changes**.

### When Create is disabled {#disabled-create-and-save}

**Create** (and **Save** in edit mode) is disabled while any step has a
blocking (red) error; amber warnings still let you create. The footer names
the first step to fix, and clicking the step name jumps to it; the button's
tooltip says the same. An invalid name blocks. A name that's already taken
is reported under the name when you click **Create**, and blocks until you
change it. A missing name doesn't disable the button: clicking **Create**
tells you "Name is required". The name is checked when you leave the field.

**If you've reached your agent quota,** creating another agent fails. When a
quota applies, the footer shows how many agents you have, as **N / M agents**.
If you're at the limit, the dialog stays open with everything you filled in and
shows the error. Delete an agent you no longer need, or ask an admin for a
higher [quota](../admin/settings.md#agent-quota).

### Hive preview

The **Hive preview** on the right of every step draws the agent the way the
[Hive view](agents.md#hive-view) will: a central amber hex for the agent
(name, type, status), surrounded by smaller hexes for each capability and
custom skill. Hexes use the capability's label (e.g. "TOOLS", "WEB", "REG")
or the skill's label. Both views use the Capabilities tab's order, followed
by attached custom skills that have **Show on the Hive view** enabled. The
first ring has six positions, clockwise from the top right, followed by a
second ring of twelve. In edit mode, added hexes use their catalog position;
removed hexes stay in their saved position and show a **−** badge. The **+N**
hex lists any items beyond the 18 positions. The counts below the hexes still
include every attached capability and custom skill, including skills hidden
from the map. Below the hexes are a legend, the Pod Security level the
namespace will get (e.g. BASELINE), and the number of attached credentials.

## After creating

**Create** checks the request first (name taken, an invalid repository,
missing credentials, ...) and shows any problem in the dialog. Then the
dialog closes and the new agent appears right away as **Provisioning**. If
the agent has repositories, its status message follows the clone: "waiting
for volumes", "pulling images", then "cloning repositories" with how long
the clone has been running. A persistent agent moves to **Running** when it's ready; a task
agent goes through **Running** to **Succeeded** or **Failed**. See
[Phase badge](agents.md#phase-badge) for every phase.

If creating it fails in the cluster, it stays in the list as **Failed**
with the reason, and a banner shows the error; AgentHive keeps retrying.
Its [Status tab](agent-page.md#status) shows which step failed and why. If
a repository couldn't be cloned, it shows git's own error for that
repository, with a hint for common causes (an SSH key the host doesn't
accept, a repository that doesn't exist or isn't readable, a host that
can't be reached, a missing branch). Use **Edit & retry** there to fix the
cause, or **Delete**.

Next: [work with the agent](agent-page.md) from its page, or manage it from
the [Agents table](agents.md#row-actions).

## Create from a backup file

Open **New instance** on the Agents page and switch to **From backup file**.
Select the backup file and enter the passphrase used when it was made. Only the
start of the file is read for the preview, which shows the agent name, volumes,
credentials and capabilities that can be restored.

Choose a new name. For any credential that cannot be attached automatically,
select an available replacement or **Leave out**. AgentHive also lists
capabilities that are not available on this install. **Create from backup**
uploads the complete file and creates the agent with its restored volumes
before it starts. Keep the page open until the upload finishes. If the upload
is cut off, ask an administrator to check the [file upload and ingress
limits](../admin/install.md#file-uploads), then try again.

This flow creates the agent directly from the backup. It does not open the
full **New instance** settings dialog; you can edit the agent after it is
created.

## Edit mode

![Edit agent — name locked, Pending changes, Save](../images/edit-review-diff.png)

**Edit** on a persistent agent opens the same dialog, filled in with its
current configuration. Task agents can't be edited; re-run them or create a
replacement.

- **Name, agent type, mode, repositories, a restored config and StorageClass**
  are locked, "set at creation". Storage sizes can grow but not shrink; see
  [Resize volumes](#storage).
- Runtime class and volume retention can be changed; a runtime-class
  change rolls the pod. Capability settings can generally be changed too. Turning code-server on or off updates the pod and may restart it; its data stays on the existing persistent volume.
- Tabs with changes show a blue dot. The Hive preview shows a **PENDING
  CHANGES** chip, a **+** on new hexes, and a legend for added and removed.
  Under Review, **Pending changes** lists what changed (e.g. "Browser
  Added").
- You can save from any step.

**Save** keeps the dialog open on **Applying…** and lists the steps as
AgentHive applies the change; when it's done, the dialog closes. If
applying fails, the dialog stays open with your changes and the error
(*Saved, but applying it failed…*): the change is saved, the agent shows
**Degraded**, and AgentHive keeps retrying, so fix it there and save again.
**Close, keep applying in background** closes the dialog without waiting.

Many changes only take effect when the pod restarts. A running agent then
shows **Restart pending**, and you choose when to restart it; see
[Restart pending](agents.md#restart-pending).

### Missing credentials and skills

![Edit dialog with a missing credential](../images/edit-missing-reference.png)

A credential or custom skill that's attached to an agent can't normally be
deleted from the UI, but it can disappear if it was deleted outside
AgentHive. A credential can also become unavailable to you when an admin
stops sharing it. The running agent keeps working because its pod has its
own copy.

When an admin edits another user's agent, the owner's personal credentials
remain available there and aren't marked as no longer shared.

When you open **Edit** on such an agent, each missing item is a red row,
with **Remove**, where you'd normally see it:

- an environment credential under **Credentials → Environment secrets**:
  a deleted credential says **Deleted. Remove it to save.**; one no longer
  shared with you says **No longer shared with you. It stays attached; remove
  it to detach.** The row shows its ID if its name is unavailable;
- a file credential under **Credentials → Files** shows the same deleted or
  no-longer-shared message;
- a registry credential under **Capabilities → Docker build → Configure**;
- a custom skill under **Skills**: "This skill no longer exists in the
  library.";
- a missing SSH key as a red line under the **SSH deploy key** list: pick
  another key or none. An SSH key that's only no longer shared with you
  stays attached, with the same "No longer shared with you" note, and
  doesn't block saving.

The step's tab gets a red dot and the footer says which step to fix. A
deleted credential blocks **Save** until you remove it. A credential that's
only no longer shared stays attached and doesn't block saving; remove it to
detach it. Missing custom skills and deleted SSH keys still need to be removed or
replaced before saving. See [Credentials](credentials.md#credentials-in-multi-user-mode).

## See also

- [Agents and the Hive view](agents.md): phases, restarts and updates
- [Tasks](tasks.md): task agents and tasks on persistent agents
- [External URLs](external-urls.md): hostnames, domain settings and passwords
- [The harness](../concepts/harness.md): what an agent's environment is
  made of, and its security boundaries
- [Storage](../reference/storage.md): volume inventory, retention and lifecycle
- [API reference](../api/index.md): the REST API behind every option
