# All agent options

Every setting in the dialog that creates and edits an agent, in the order you
see it. Use this page to look something up. To create an agent step by step, see
[Create an agent](../use/create-agent.md). For what you can change later, see
[Edit an agent](../use/edit-agent.md).

Some settings may be locked for non-admin users; see
[Field gating](../admin/users-and-access.md#field-gating-for-non-admin-users).

## Agent

The name, agent type, mode, LLM gateway and saved config are always visible. The
rest is under **Advanced**.

![Advanced expanded: Runtime class, Agent image, Storage](../images/new-instance-advanced.png)

### Name

Lowercase letters, digits and hyphens, up to 63 characters.
Used as the display name and lookup key. **Can't be changed after
creation.**

Each agent gets its own Kubernetes namespace, `hive-<id>`, where the ID is
a random 12-character string chosen by AgentHive. The agent's name is never
used as a Kubernetes object name.

### Agent type {#agent-type}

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
[AgentDefinition field reference](agent-definition.md).

### Mode {#mode}

- **Persistent**: a Kubernetes StatefulSet that runs until you stop or delete it, with
  persistent config, data and workspace volumes. You work with it in its
  terminal, and can queue [tasks](../use/tasks.md#tasks-on-persistent-agents) on
  it.
- **Task**: a one-shot Kubernetes Job that runs your **Task instructions** to
  completion, for example `Run the test suite and summarize failures.` It
  runs non-interactively, gets no public hostnames, and can't be edited
  after creation, only re-run. See
  [How a task agent differs](../use/tasks.md#how-a-task-agent-differs).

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

When you clear the box, or configure a provider only in `opencode.json`, and
set no `model`, AgentHive adds one at creation so that sessions don't start on
OpenCode's public free models. It uses the first model, in alphabetical order,
of your own providers, then the endpoint's first model. A provider entry
without a `models` list is skipped; set `model` yourself in that case.

#### Gateway credential names {#llm-gateway-credential-names}

With the built-in gateway wiring, attach an environment credential named
`LLM_API_KEY` for **opencode**, **Codex CLI** and **pi**, or `ANTHROPIC_API_KEY`
for **Claude Code**. The value is whatever that gateway expects (often a
virtual key), not necessarily a provider API key. Codex's generated system
config references `LLM_API_KEY`; its user config can override the system
defaults. For Codex with an OpenAI key directly, use `CODEX_API_KEY`
instead. Custom opencode providers and other auth schemes may need their
own configuration, which these gateway fields don't provide.

### Start from a saved config {#restore-from-saved-config}

**Start from a saved config** starts the new agent from a compatible
[saved config](../use/credentials.md#saved-configs), as declared by the selected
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
- Other configuration sources, including `opencode.jsonc`, may affect the
  effective values. Precedence can vary with the opencode version.
- To look for conflicts, open a terminal in the opencode container and run
  `opencode debug config`, in versions that support it. Treat its output as
  sensitive: it may contain credentials or API keys.
- To fix a conflicting `opencode.jsonc`, back it up, edit it in the agent's
  config directory, then save a new config (saving captures the agent's
  current state; it doesn't update an existing snapshot).
- Workspace-level `.opencode` directories aren't part of saved configs.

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
filter agents](../use/agents.md#tags-and-filters).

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

You can change the runtime class after creation. A running agent then shows
**Restart pending**, and the change applies when you restart it. An edit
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
[Toolbox](../use/capabilities/toolbox.md) row of the Capabilities step.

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
[Storage](storage.md#temporary-workspace-for-tasks) for details.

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
[Storage](storage.md)
for the full volume inventory.

**Resize volumes:** in **Edit → Agent → Advanced → Storage**, increase one
or more sizes and save. Some storage systems finish expanding only after the
agent restarts; in that case the agent shows **Restart pending** with the
reason **Volume resize finishes on restart**. Task agent sizes can't be
changed after creation.

![Edit → Agent → Advanced → Storage, with the volume sizes, the home folder size and the folders to keep](../images/edit-storage.png)

### Home folder size {#storage-home-folder-size}

The limit of the agent's home folder, under **Advanced → Storage → Home
folder**. The home folder is temporary: it's on the disk of the machine the
agent runs on, takes space only as files are written, and is emptied when the
agent restarts. An agent that writes more than the limit is restarted, so
raise it if the [Status tab](../use/agent-page.md#status) reports that.

Leave it empty to follow the default in **Settings → Storage** (10Gi unless an
administrator changed it). It can be made larger or smaller, and applies after
the next restart. Tasks have the same setting. For a task with a temporary
workspace, the task's disk limit is the workspace size plus the home folder
size.

See [Temporary home folder](storage.md#home-folder) for what counts toward the
limit.

### Folders to keep {#folders-to-keep}

Folders in the home folder that survive a restart, for persistent agents only.
None is kept by default. Tick a ready-made choice or add up to four of your
own:

- **~/.config**: settings and logins of command-line tools
- **~/.local**: data and programs that tools install for the user
- **Add folder**: any other folder in the home folder, such as `~/.aws`. Type
  it as `~/.aws` or with its full path. Single files, folders inside each
  other, and folders AgentHive already manages (such as `~/.ssh`) aren't
  accepted.

**Logins saved in these folders are kept too**, and are part of
[agent backups](security.md#agent-backups). Saved configs don't include them.

Kept folders are stored on the agent's Data volume and use its space, not the
home folder's limit. When you add a folder to an existing agent, it starts
empty after the restart: copy what you need to `/workspace` first. When you
remove one, its data stays on the volume and comes back if you add the folder
again.

### Resources {#resources}

![The Resources part of Advanced, with a memory request above the limit](../images/new-instance-resources.png)

Under **Advanced → Resources**, set a CPU request, memory request, CPU limit
and memory limit for the agent's main container. A request tells Kubernetes what amount
to plan for when choosing a node for the agent. The memory limit caps how much
memory the agent can use; exceeding it can cause the container to be stopped.
All [terminal tabs](../use/agent-page.md#terminal-tabs) on the agent page run in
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

A hostname gives one part of a persistent agent its own web address. You don't
need one to use the agent in AgentHive. By default a new agent has none, and task
agents never get one.

- **opencode's web UI**: under **Advanced → Exposure**.
- **The terminal, browser, code-server and web share**: in the capability's
  **Configure**.

If an admin turned on **Give new agents a public hostname by default**, a field
you don't touch gets the generated address. After you type one, **Use default**
goes back to it.

[External URLs](../use/external-urls.md) explains the choices, the generated names, and
what happens when two agents want the same hostname.

### Passwords {#passwords}

The server password protects opencode's web UI and its optional terminal;
for terminal agents it protects their terminal. An opencode web UI URL can
instead use AgentHive sign-in, but scripts and `opencode attach` from outside
the cluster need Password mode. If another URL still uses the server
password, its copy button remains available. If you leave the password
blank, AgentHive generates one. Browser and code-server have their own
passwords. These passwords are separate from your
[credentials](../use/credentials.md), and can be changed after creation.

The Agents table's **Copy … password** buttons fetch them on demand for
anything with a public URL; the dashboard's embedded tabs need no
password. Passwords are a convenience, not internet-grade authentication:
put a real authenticating proxy in front of anything on a public URL. See
[External URLs](../use/external-urls.md#sign-in-to-an-external-url) and the
[security model](../concepts/security-model.md).

Terminal, Browser and opencode web UI URLs can instead use **AgentHive
sign-in**. A user needs an AgentHive session and access to the agent. Scripts
must use Password mode.
The mode is stored with the URL, is carried by templates and backups, and is
not changed by an unrelated edit.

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

## Repositories {#repositories}

![Add repositories picker](../images/new-instance-repo-picker.png)

Add the git repositories to clone when the agent is created. **Add
repository** opens a picker with your saved
[repositories](../use/credentials.md#repositories), with search and
All/Mine/Shared chips, and **Add by SSH URL** for a repository used by this
agent only (it isn't saved to the Repositories page).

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
  "Pick one in Credentials →" link to [Credentials](#credentials).

Repositories **can't be added after creation**: the clone runs once, when
the agent is installed.

## Capabilities {#capabilities}

Each capability has its own page with its settings, requirements and security
notes. See [Capabilities](../use/capabilities/index.md) for the list and for how to add
and configure them.

## Skills {#skills}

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

## Credentials {#credentials}

Attach [credentials](../use/credentials.md) from your library:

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

### Environment variables {#environment-variables}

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

See the [agent environment reference](agent-environment.md) for
the environment variables AgentHive manages, including reserved names.

### Files {#files}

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

## Network {#network}

![The Network step under Restricted egress: egress presets with rule summaries, the Always allowed box, and Build egress with Internet only preselected](../images/new-instance-network.png)

The **Network** step appears between Credentials and Review if an admin has
switched **Agent egress** to **Restricted** on the
[Network page](../admin/network.md#agent-egress-presets), or has set the
[egress proxy](../admin/network.md#egress-proxy) to anything but **Off**.
Otherwise agents can connect anywhere the cluster allows, so there is nothing
to choose.

- **Use the egress proxy** sends web traffic, Git and Docker builds through
  AgentHive's proxy, which logs each host and refuses private addresses. The
  label beside it shows your admin's setting: **Optional** (off unless you turn
  it on), **Default** (on unless you turn it off) or **Required** (always on).
- **Skip the proxy for** lists host names, names that start with a dot (every
  host under them) and single IP addresses that the agent connects to
  directly; at most 32. The agent gets them in `NO_PROXY`. Each one also needs
  a preset that opens it. The agent's own services, the Kubernetes API and the
  names from its presets are always in the list.
- **This agent couldn't reach its model** appears if the proxy would refuse
  the address of the agent's LLM gateway. **Add preset** or **Add name** fixes
  it. The warning doesn't stop you from saving.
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
  [Docker build](../use/capabilities/docker-build.md#build-egress).
- With **AgentHive access**, **Egress presets children may use** limits
  the presets of the agents this one creates; see
  [AgentHive access](../use/capabilities/agenthive-access.md#egress-presets-for-children).

Preset changes on an existing agent apply live: saving a network-only
change doesn't restart the agent. Changes to **Use the egress proxy** and
**Skip the proxy for** apply at the agent's next restart.

## See also

- [Storage](storage.md): every volume, and what happens to it
- [The harness](../concepts/harness.md): what an agent's environment is made of
- [API reference](../api/index.md): the REST API behind every option
