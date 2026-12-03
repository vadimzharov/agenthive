# UI guide

A tour of the admin UI. The sidebar lists every page, plus each running
instance under **Agents** for one-click access to its terminal.
Just above the version label, **Documentation** and **API reference** links
open the built-in docs site in a new tab. The login page also has a
Documentation link for users who are not signed in.
The bottom of the sidebar shows the running AgentHive version, the same
value as `GET /api/version`: a release tag such as `v1.2.0`, which links to
its GitHub release notes, or `sha-<shortsha>` for a dev build.
On desktop, use the **Collapse sidebar** button beside the AgentHive title to
show more page space; **Expand sidebar** restores navigation. The choice is
saved in this browser and does not change the mobile navigation drawer.

The screenshots come from a demo install with throwaway data (`example.com`
hostnames, fake credentials).

## Path URLs

Every page and agent tab has a unique, shareable URL path. The browser
Back/Forward buttons work correctly, and deep links (copied URLs, bookmarks,
page reloads) open the right page instead of a 404.

| Page / tab | URL pattern |
|---|---|
| Agents list | `/agents` |
| Agent page (default tab) | `/agents/<id>` |
| Agent terminal | `/agents/<id>/terminal` |
| Agent shell (Bash) | `/agents/<id>/shell` |
| Agent browser | `/agents/<id>/browser` |
| Agent status | `/agents/<id>/status` |
| Agent output (task) | `/agents/<id>/output` |
| Settings | `/settings` |
| Harness | `/harness` |
| Credentials | `/credentials` |
| Repositories | `/repositories` |
| Saved configs | `/saved-configs` |
| Saved config files | `/saved-configs/<id>/files` |
| API keys (local auth mode) | `/api-keys` |

The root path `/` redirects to `/agents`. Unknown paths (e.g. `/what/ever`)
are replaced with `/agents`. An unknown agent ID is replaced with `/agents`
and shows "Agent not found". An unknown tab for an agent is replaced with
the default tab (Terminal for persistent agents, Output for tasks).

Task instances that finish while you're on TTY, Bash or Browser are
redirected to Output. The Status tab stays reachable for finished tasks.

## Multi-user

In `auth.mode=local` and `auth.mode=proxy`, AgentHive distinguishes between
**admin** and **user** roles. The UI adapts to your role: admins see
everything, non-admin users see only their own resources. In `auth.mode=none`
everyone is an admin and none of the multi-user features appear.

### Logging in (local mode)

![Login page](images/login.png)

With `auth.mode=local`, the first thing you see is the login page. Enter your
username and password. On first start, AgentHive creates an initial admin
account; read its credentials from the `agenthive-initial-admin` Secret
(see [installation.md](installation.md#local-accounts-authmodelocal)).

After logging in, the sidebar shows your username and a **Logout** button.

### Proxy mode sidebar

In `auth.mode=proxy`, the sidebar shows your email or name (from the proxy's
identity headers), but no **Logout** button — the proxy owns the session.

If your session expires, the UI shows **Session expired** with a **Reload**
button.
Reloading redirects you to the proxy's login flow.

![Session expired view](images/session-expired.png)

For this to work, the proxy must answer unauthenticated API calls with `401`
(not a redirect). For oauth2-proxy, set `--api-route=^/api/`.

### Non-admin users

Non-admin users see a restricted set of pages in the sidebar: **Agents**,
**Credentials**, **API keys**, **Repositories** and **Saved configs**. The **Settings**
and **Harness** pages are hidden entirely — those are admin-only. The API keys
page is available only in local and proxy auth modes.

If a request is refused anyway (for example, an admin demoted you while the
page was open), the UI shows **Access denied** -- "You don't have permission
to view this resource." -- and the server stays the authority either way.

Non-admin users can create agents, manage their own credentials, repositories
and saved configs, but cannot change fleet-wide settings, manage the Harness
catalog, or access another user's resources. See [security.md](security.md)
for the full access model.

## Agents

![Agents table](images/agents.png)

The **Agents** page lists every instance: one Helm release in its own
namespace, `hive-<id>`, shown under the instance name. Click the name to
open the instance's own page (the same page its sidebar entry opens). Each
row shows the agent type, the live phase, the public URLs and actions.

### Owners and visibility (`auth.mode=local` / `proxy`)

In `local` and `proxy` mode, each instance has an owner — the user who
created it. Under the instance name, the table shows "by alice" (or
"Unowned" for instances created in `none` mode that haven't been assigned).

![Admin agents table with each owner under the instance name](images/admin-table.png)

**Non-admin users** see only their own agents. They can't see, open, or
change another user's agents.

![Non-admin agents view](images/alice-agents.png)

**Admins** see all agents, with the owner under each name, and get an owner
filter dropdown (All owners / Mine / Unowned / per user). The filter applies to
both the table and the Hive view, and is remembered in the browser.

![Admin owner filter — Mine (empty)](images/admin-filter-mine-empty.png)

![Admin Hive view filtered by owner](images/admin-hive-filter-bob.png)

### Change owner

Admins can transfer an instance to another user with the **Change owner**
button (row action). The dialog asks for the target user. If the target user
already has an instance with the same name, the transfer fails with `409`
(per-owner name uniqueness). An invalid subject returns `400`. The owner is
entered as a subject: `local:<user>`, `header:<user>`, `jwt:<issuer>#<sub>`,
or `none:` for unowned.

After a successful transfer, the previous owner loses access immediately,
including terminal and browser links they already had open.

### Owner banner

When an admin opens another user's agent page, a banner at the top says
"You're viewing alice's agent". For unowned agents, it says "an unowned
agent".

![Banner — viewing another user's agent](images/09-banner-bob.png)

![Banner — unowned agent](images/08-banner-unowned.png)

In `auth.mode=none`, none of this appears: there's no Owner column, no
filter, no banner, and no Change owner button.

![None mode — no owner UI](images/10-none-mode.png)

The URL columns are **Terminal**, **WEB UI** and **IDE**. Each cell has two
icon buttons instead of the printed URL: **Copy** copies the URL (the icon
turns into a check for a moment) and **Open** opens it in a new tab. Hover
either one to see the full URL. A cell shows `—` when the instance has no
such URL.

- **Claude Code and Codex**: the agent's URL is its terminal, so it's under
  **Terminal**, and **WEB UI** is `—`.
- **opencode**: **WEB UI** is opencode's web UI. **Terminal** is the
  optional extra terminal, `—` when it's off.
- **IDE** is code-server, when enabled.

The image isn't in the table; see it in the edit dialog. The browser URL is
on the instance page's **Browser** tab.

Row actions:

- Surface-specific copy buttons fetch only the selected password when clicked:
  **Copy TTY password** (username `admin`), **Copy UI password** (username
  `opencode`), or **Copy UI/TTY password** when both opencode surfaces share
  the same password; **Copy browser password** (username `admin`) and **Copy
  IDE password** are separate. The IDE is password-only and has no username.
  The public URL columns show the corresponding username beside each link.
- **Save config** saves a restorable snapshot for a future instance. Claude
  Code and Codex snapshots include login and session history; opencode
  snapshots include config files only, without login or session history. See
  [Saved configs](#saved-configs).
- **Edit** opens the same dialog as create, with create-only fields locked.
  If the instance still refers to a credential or custom skill that no
  longer exists, the dialog says so; see
  [Missing credentials and skills](#missing-credentials-and-skills).
- **Delete** removes the instance **and its namespace, including all
  volumes**, unless the instance's [volume retention](#volume-retention) is
  **Retain**. You have to confirm; the confirmation says which of the two
  will happen.
- **Deletion protection** on the agent page or in **Edit** prevents API/UI
  deletion until you turn it off. Protected agents show a lock in the agents
  table, and their Delete buttons are disabled with an explanation.
- **View output** (task instances) opens the agent page's **Output** tab.
  While the task is still running, it shows a live log streamed from the pod
  via SSE, with a **Follow** checkbox to auto-scroll. If the connection drops
  the stream reconnects automatically and resumes from where it left off (no
  duplicate or missing lines). Once the task finishes, the tab shows the full
  captured output (ANSI codes stripped).

### Task instances

Task-mode instances show a neutral **Task** badge (with a checklist icon) to
the left of the phase badge in the table view, distinguishing them at a
glance from persistent instances. The tooltip on the Task badge shows the
phase and, for completed tasks, when it finished (e.g. "Finished 5m ago").
In the sidebar, task instances use a checklist icon instead of the terminal
icon, with a tooltip of "*name* — one-shot task".

### Finished task workspace

Finished task pages have a **Workspace** tab. Choose **Open workspace** to start a temporary shell on the task's workspace volume, then **Close** when finished. The shell starts in `/workspace`. The helper closes after 30 minutes idle and has an eight-hour maximum lifetime. The tab displays attached credential names grouped by kind (Env, SSH, Registry); it never displays credential values. If the workspace volume is unavailable, the page explains that the volume is gone or unavailable.

### Show finished tasks

When one or more finished tasks (Succeeded or Failed) exist, a **Show
finished tasks** toggle appears next to the Table/Hive view switcher. It's
checked by default. Unchecking it hides finished tasks from the table and
hive views (persistent instances are never filtered out). When off, the
toggle shows the count of hidden tasks, e.g. "Show finished tasks (3
hidden)". The setting is not persisted — refreshing the page shows all
tasks again.

### Tasks on persistent agents {#tasks-on-persistent-agents}

Persistent agents have a **Tasks** tab for detached work that runs alongside the interactive agent session. Submit work with **Run task…** in an agents table row or **Run task** on the Tasks tab. The row action is available only for persistent agents and is disabled unless the agent is Running.

![Run task dialog with instructions, working directory and timeout](images/tasks-01-run-dialog.png)

The Run task dialog accepts instructions up to 64 KiB, counted in UTF-8 bytes; the dialog shows the byte count. Under **Add repositories…**, choose saved repositories to clone for the task. Repositories already attached to the agent are pre-checked. The working directory defaults to `/workspace/tasks/<id>`. Choose a timeout of 30 minutes, 60 minutes (the default), or 2 hours. Submission errors appear inline, including a full queue (10 waiting tasks), a stopped agent, or an agent that is not Running.

The Tasks tab separates the running task, the FIFO queue, and history. Select a task to see its details. The running task shows a live log, elapsed time, and **Cancel**. Every queued entry has a cancel button; cancelling a queued task takes effect while another task is running. History keeps up to the last 20 tasks and shows status, exit code when available, duration, and reason when present. Select a finished task to view its output, capped at the last 64 KiB. Succeeded or failed tasks can be submitted again with **Run again**. The dialog is prefilled with the original task preview; only the first 2 KiB of instructions are retained, with a note when truncated. **Purge** removes a terminal task and its saved output.

![Tasks tab showing a running task, live log, queue, and cancelled task in history](images/tasks-03b-queued-cancelled.png)

An active task appears as a chip on its agent's table row and the Hive hub, for example **TASK 3m · 1 queued**. The table shows the full status text; the narrower Hive hub shortens it to **TASK 3m +1** (or **+1 queued** if only queued work remains). Hover or focus the Hive chip to see the agent context and the full task status. Click the chip to open that agent's Tasks tab. While a task runs, a banner on the agent page warns that typing in TTY can interfere with the task.

![Running task chip on the agents table](images/tasks-04a-table-chip.png)

Actions that stop or replace the agent explain which tasks they affect. **Stop** cancels the running task and all queued tasks. **Restart** and **Update with restart** cancel only the running task; queued tasks stay queued and run after the restart. **Delete** cancels all tasks, including queued tasks.

![Stop confirmation showing task cancellation warning](images/tasks-05a-stop-dialog.png)

![Finished task details and captured output](images/tasks-06a-finished-output.png)

For request fields, status values, authorization, and endpoint behavior, see the [persistent-agent task API](api/index.md).

### Stopping and starting agents

Persistent agents can be shut down from the **Stop** action in a table row. The confirmation preview lists the workloads that will be scaled down. Stopped agents show a **Stopped** badge and the Hive view renders them grey and faded. On the agent page, use **Start agent**; the page explains that workspace, config and credentials are kept. TTY, Bash and Browser controls are unavailable while stopped, and Save config is disabled. Starting applies the current chart. Tasks cancelled by Stop are not resumed.

### Phase badge

The phase badge says where an instance is:

| Phase | Meaning |
|---|---|
| **Provisioning** | Being created, or its new pod is still starting (a volume binding, an image pulling) for up to 5 minutes. |
| **Stopping** / **Starting** | Stop or start is being applied. |
| **Stopped** | A persistent agent has been scaled down; its stored data is retained. |
| **Updating** | An edit is saved and being applied. |
| **Running** | Up (for a task: still running). |
| **Degraded** | Not up: a container is crash-looping or failed, its image can't be pulled, the pod still isn't running after 5 minutes (e.g. no node can fit it), or the last edit failed to apply. The reason line says which. |
| **Failed** | Creating it failed (or, for a task, the task failed). |
| **Succeeded** | A task that finished successfully (only appears for task-mode instances). |
| **Deleting** | Being deleted; it disappears from the list when it's gone. |

Under the badge, a line says what's going on:

- While a change is being applied: a progress bar, the step count, the time
   since it started, and the current step, e.g. *Workloads ready: starting:
   buildkitd 0/1 ready (ContainerCreating)* while buildkitd starts, or
   *Workloads ready: starting: agent pod Unschedulable: …* while the volume
   binds.
- When an instance is **Degraded** or **Failed**: the reason, taken from
  the pod, e.g. *agent: CrashLoopBackOff (6 restarts, last exit 1)*,
  *agent: ImagePullBackOff (image node:does-not-exist)*, or, for a create
  whose clone failed, *clone git@github.com:acme/api.git: Permission denied
  (publickey).*

Click the badge or that line to open the instance's
[Status tab](#working-with-an-instance) with the full picture.

### Staying up to date

The Agents table, the Hive view and the sidebar's list of agents refresh by
themselves, with no need to reload the page:

- every **5 seconds** normally;
- every **2 seconds** while any instance is being created, updated, deleted
  or restarted, so progress shows as it happens. A running task alone
  doesn't speed it up: tasks take a long time, and the 5-second refresh
  still catches when one finishes.

After you create, edit, delete or restart an instance, the list refreshes
right away instead of waiting for the next tick. Refreshes never overlap: a
refresh asked for while one is in progress runs as soon as it's done.

While the browser tab is hidden (another tab in front, the window
minimized), refreshing pauses. When you come back to the tab or the
window, the list refreshes at once and the regular refresh resumes.

If AgentHive can't be reached for a while, the page keeps showing the last
list it got and keeps trying; it catches up when the connection is back.

An amber **Restart pending** badge means an edit changed something the
running pod only reads at startup. After editing from the Agents list, the
saved agent opens the restart confirmation; on the agent detail page, save
closes the edit dialog and refreshes the page, and you can return to the
Agents list and click **Restart pending** when ready. The confirmation lists
what has not been applied and explains that the agent pod and its terminal
session will be replaced while workspace files are kept. Choose **Cancel**
to leave the agent running, or **Restart now** to apply the changes. Restart
is always an explicit choice for a running agent.

If a task is running, the confirmation names it and warns that restarting
cancels it. Queued tasks stay queued and run after the restarted pod is
ready. A pod that never started is handled differently: saving a fix
replaces its stuck pod automatically, as described below.

**Update available.** When AgentHive's chart or fleet settings change,
existing agents show an "Update available" indicator. Clicking it opens a
dialog with the diff of what will change. Common update reasons:
- **rendered by an older AgentHive** — the agent was last rendered by a
  previous AgentHive version;
- **buildkit isolation** — the fleet's buildkit isolation mode changed on
  the Harness page;
- **buildkit certificate expires soon** — the mTLS certificate for
  buildkitd is approaching expiry and will be rotated;
- Capability image, resource, or routing changes.

The one exception is a pod that never started: a bad image tag, a broken
setting, or resources no node can fit. If you save a fix for such an
instance, AgentHive restarts its stuck pod right away, and the Agents page
shows a blue notice: *Saved "name". Restarted its stuck pod to apply the
update*, followed by the pod and the reason. A pod that is up and Ready
still waits for you to click **Restart pending**.

### Hive view

![Hive view](images/hive.png)

**Hive** shows the same instances as a map: each agent in the middle, with
its enabled capabilities around it (toolbox, terminal, registry, Kubernetes
awareness, browser, IDE, ...). The **TOOLS** hex means the instance has the
toolbox; hover it to see which image. An agent without a TOOLS hex runs
without a toolbox (see [Toolbox on or off](#toolbox-on-or-off)). You can
change the hex labels on the Harness page. Hover the agent in the middle for
its name, type and phase, with a second line for the step in progress or
the reason it's Degraded or Failed.

The map keeps its layout across refreshes. Clusters move only when an
agent is added or removed (or the window is resized): the map then spreads
them out again, shrinking them a little as more agents join so everyone
still fits without scrolling.

Custom skills can appear on the map too. When a skill has **Show on the Hive
view** on (Harness → Skills), every agent it's attached to shows an extra,
outlined hex with the skill's label after its capability hexes. A purple
border means that agent runs an older version of the skill; save the agent
to apply the new one. Hover a skill hex to see the skill's name and
description. An agent has room for 18 hexes around it. If it has more
capabilities and skills than that, the last hex shows **+N** and its
tooltip lists the rest.

Task-mode instances show a **TASK** pill (with a checklist icon) below the
agent label in the hub hex. Finished tasks (Succeeded or Failed) are
dimmed slightly on the map; hovering them restores full opacity. The
**Show finished tasks** toggle (see above) also applies to the hive view.

## Creating an instance

![New instance — Agent step](images/new-instance.png)

**New instance** opens a six-step dialog. The header shows the dialog title,
the agent name field, and type/mode pills. Across the top, six tabs navigate
the steps. Each tab has a numbered circle, the step label, and a subtitle.
A dot on a tab marks a blocking error (red), a warning (amber) or, in edit
mode, a pending change (blue). The footer has a status line and **Cancel**,
**Back**, **Next** and **Create**. **Create** works from every step: with the
defaults, every step after Agent is optional. The **Live hive preview** on the
right shows the agent as you build it.

| Step | What you set |
|---|---|
| 1. Agent | Name, agent type (opencode, Claude Code, Codex CLI), mode (persistent or task), LLM gateway, and — in the collapsed **Advanced** section — runtime class, agent image, storage, volume retention, the opencode web UI hostname (opencode only), and opencode.json. Each field has a **?** help button with a popover and a "Learn more" link to this guide. |
| 2. Repositories | Saved repositories to clone, or add by SSH URL. Branch, clone path, and "Clone into a subdirectory" options. |
| 3. Capabilities | Add capabilities from the catalog (Toolbox, Browser, Docker build, Container registry, …). Each row has View / Configure / Remove and chips such as NEEDS TOOLBOX and + SKILL. The **Toolbox** is configured here too (image, delivery). **Terminal** is pre-added for persistent agents. For Claude and Codex it shows a "built in" chip and Remove is hidden (it cannot be removed). The Terminal row's Configure button lets you set an external TTY URL (the agent's main host). |
| 4. Skills | Built-in skills that come with capabilities (locked, "automatic"), plus library skills you add. A **View** button opens the read-only SKILL.md for built-in skills. |
| 5. Credentials | SSH deploy key (with "NEEDED TO CLONE YOUR REPOSITORIES" chip), and environment secrets. Values are write-only. Registry credentials for pushes are a setting of **Docker build** (Capabilities → Configure). |
| 6. Review | One row per area with **Edit →** to jump back. Pod security level and reason. In edit mode, a **Pending changes** diff with added/removed indicators. |

### Step 1: Agent

![Agent step — LLM gateway "None", collapsed Advanced](images/new-instance.png)

The Agent step shows agent type tiles, mode tiles, the LLM gateway selector
(None, saved endpoints, or custom), and a collapsible **Advanced** section.

![Advanced expanded: Runtime class, Agent image, Storage](images/new-instance-advanced.png)

The Advanced section contains:

- **Runtime class** — which container runtime the pod runs under.
- **Agent image** — the agent image (repository/tag, auto-filled from the agent's default on the Settings page). The toolbox image isn't here: it's the Toolbox row on the Capabilities step.
- **Storage** — config/data/workspace size requests and [volume retention](#volume-retention). Persistent instances use PVCs for all three; task instances use `emptyDir` for config and data (unless restoring a saved config) and a PVC for workspace. Changing persistent-agent sizes can make the Helm update fail because StatefulSet claim templates are immutable; task workspace and restored-config PVCs are not resized by this edit path.
- **Exposure** — the agent UI's public hostname (see [Hostnames](#hostnames)) and, for opencode, its server password.
- **opencode.json** (opencode only) — see [Editing opencode.json](#editing-opencodejson).

The footer on the Agent step reads "Ready: every remaining step is optional."
with **Cancel**, **Next: Repositories**, and **Create** buttons. The **Create**
button is available from any step so you can skip remaining steps.

Name, agent type, mode, repositories and restored config can't be changed
after creation. Persistent agents can otherwise be edited, with caveats for
storage sizes and code-server changes. Task instances cannot be edited.

For OpenCode, Claude Code and Codex CLI, the Agent step's **Start from a saved
config** picker is available in persistent and task mode. Admins see the
config owner beside configs belonging to other users. In task mode the saved
config is restored into the config PVC once; reruns reuse that PVC. The saved
Claude Code and Codex saved logins can be stale if expired or rotated after
the snapshot, so save a fresh config when needed. OpenCode saved configs
restore provider configuration files only; attach the provider's required
environment credential or use another supported noninteractive authentication
method for a task. For Codex, the restored `config.toml` overrides the
instance's model and provider settings. For Claude, an attached
`ANTHROPIC_API_KEY` takes precedence over the restored subscription login. For
OpenCode, the fleet-managed `opencode.json` subPath overlay replaces the
restored `opencode.json` on the PVC at mount time, covering only that single
file. In the tested OpenCode 1.19.6 configuration, a restored or user-created
`opencode.jsonc` in the same directory overrides the mounted global
`opencode.json`. Other configuration sources may also affect effective values;
precedence can vary with OpenCode version and configuration. To inspect for
conflicts, open a terminal
in the opencode container and run `opencode debug config` in versions that
support it — treat its output as sensitive, since it may contain credentials
or API keys — to see the effective configuration values. Before intentionally
editing user configuration, preserve a backup of the affected file. To
reconcile a conflicting `opencode.jsonc`, inspect or edit the file directly
in the instance's config directory, then save a new snapshot (the save
captures the current state of the instance, not an update to an existing
archive). Note that workspace-level `.opencode` directories are not part of
saved configs and cannot be managed through the save/restore flow.

### Step 2: Repositories

![Add repositories picker](images/new-instance-repo-picker.png)

The Repositories step lets you add git repositories to clone at creation.
The **Add repositories** picker shows saved repositories with search,
All/Mine/Shared chips, and an **Add by SSH URL** option (used for this
agent only, not saved to the Repositories page).

![One repository added](images/new-instance-repositories.png)

After adding a repository, you see the branch field, the clone path
("clones into /workspace"), a **Clone into a subdirectory** checkbox with
an "Inside the agent" file tree preview, and an amber callout about the
SSH deploy key needing read access on the repository, with a "Pick one in
Credentials →" link.

### Step 3: Capabilities

![Add a capability picker](images/new-instance-capability-picker.png)

The Capabilities step starts with an **Add a capability** picker: search,
category chips (All / Build & ship / Dev tools / Kubernetes), and rows
with Core/Extension and Builtin chips and an **Add** button.

![Added · 3 capabilities](images/new-instance-capabilities.png)

Added capabilities show **View** / **Configure** / **Remove** buttons,
image information, and dependency chips such as "NEEDS TOOLBOX" and
"+ SKILL". The Hive preview on the right shows the agent hub with enabled
capability hexes (TOOLS, WEB, REG, …) and the pod security level
(RESTRICTED — the browser no longer lowers it).

### Step 4: Skills

![Added · 2 built-in skills](images/new-instance-skills.png)

The Skills step lists built-in skills that come with capabilities
("WITH BROWSER", "WITH CONTAINER REGISTRY"), marked "Comes and goes with
the capability" with a View button and an "automatic" lock. An **Add
skill** button opens the library skill picker for custom skills.

![Built-in skill viewer](images/new-instance-skill-view.png)

The **View** button on a built-in skill opens a read-only viewer showing
"Built-in skill · comes with <capability> · read-only" and the SKILL.md
mount path (e.g. `~/.agents/skills/browser/SKILL.md`).

### Step 5: Credentials

![Credentials step — SSH deploy key and env secrets](images/new-instance-credentials.png)

The Credentials step shows the SSH deploy key selector with a
"NEEDED TO CLONE YOUR REPOSITORIES" chip, environment secrets count,
an **Add env secret** button, and a "Values are write-only" note.

### Step 6: Review

![Review step — one row per area](images/new-instance-review.png)

The Review step shows one row per configuration area with an **Edit →**
link to jump back. Pod security level (RESTRICTED) appears at the bottom.

### Disabled Create and Save

The **Create** (and **Save** in edit mode) button is disabled while any
step has a blocking (red) error — amber warnings still allow creation.
The footer shows a message naming the first step to fix; clicking the step
name jumps to it, and the button's tooltip repeats the message. An invalid
name blocks. A name that's already taken is reported under the name when you
click **Create** and blocks until you change the name. A missing name doesn't
block: the button stays enabled, so clicking **Create** tells you "Name is
required". The name field is checked when you leave it.

### Hive preview

The **Hive preview** panel, on the right of every step, renders the same
hex-grid layout as the Hive view: a central amber hex for the agent
(name, type, status), surrounded by smaller hexes for each enabled
capability and custom skill. Hexes are labeled with the capability's
`hiveLabel` (e.g. "TOOLS", "WEB", "REG") or the skill's abbreviation.
Capability hexes fill ring 1 first (6 slots, clockwise from NE), then ring 2
(12 slots) if more than 6 capabilities are enabled. In edit mode, newly
added hexes show a **+** badge, and removed hexes appear faded with a **−**
badge. Below the hexes are a legend, the capability and skill counts, the
Pod security level the namespace will get (e.g. BASELINE) and the number of
attached credentials.

### Editing an instance

![Edit agent — name locked, Pending changes, Save](images/edit-review-diff.png)

**Edit** opens the same six-step dialog, pre-filled with the instance's
current configuration. The name is locked with a "set at creation" indicator.
Tabs that have changed show a blue dot. The Hive preview shows a
"PENDING CHANGES" chip, a **+** on newly added hexes, and a legend for
added/removed. Under Review, the **Pending changes** section lists what
changed (e.g. "Browser Added"). You can save from any step.

**Save** in the edit dialog keeps it open on **Applying…** and lists the
steps as AgentHive applies the change. When it's done, the dialog closes. If
applying fails, the dialog stays open with your changes and the error
(*Saved, but applying it failed…*): the change is saved, the instance shows
**Degraded**, and AgentHive keeps retrying, so fix it there and save again.
**Close, keep applying in background** closes the dialog without waiting.

**Create** checks the request first (name taken, an invalid repository,
missing credentials, ...) and shows any problem in the dialog. Then the
dialog closes and the new instance appears right away as **Provisioning**.
If creating it fails in the cluster, it stays in the list as **Failed** with
the reason, and a banner shows the error; AgentHive keeps retrying. Its
Status tab shows which step failed and why. If a repository couldn't be
cloned, it shows git's own error for that repository, with a hint for common
causes (an SSH key the host doesn't accept, a repository that doesn't exist
or isn't readable, a host that can't be reached, a missing branch). Use
**Edit & retry** there to fix the cause, or **Delete**.

### Editing opencode.json

![Warning under the opencode.json editor listing managed keys](images/opencode-json-managed-keys.png)

On **Edit**, the opencode.json editor shows the whole file the agent gets,
including the `provider.llm` block generated from the **LLM gateway** on
the Agent step. You can change settings inside that block, such as a model's
`name` or `limit`, or add an option like `timeout`, and they're kept.

The LLM gateway owns `npm`, `name`, `options.baseURL`, `options.apiKey`,
and which models exist. If you change one of these in the editor, or add a
model that isn't in the gateway's model list, a warning under the editor
lists each such key and what it becomes on save. Change those in the **LLM
gateway** instead. The full rules are in
[the API reference](api/index.md).

Saving opencode.json doesn't restart the agent. The instance shows
**Restart pending** and offers a restart, and opencode reads the new file
when it starts. If the file is invalid for opencode, for example a model
`limit` without `output`, the pod crash-loops and its log names the bad key.

### Missing credentials and skills

![Edit dialog with a missing credential](images/edit-missing-reference.png)

A credential or custom skill that's attached to an agent can't be deleted
from the UI, but it can still disappear: someone deletes its Secret or
ConfigMap directly in Kubernetes, or it was deleted before AgentHive checked
this. The running agent keeps working, because its pod has its own copy.

When you open **Edit** on such an agent, each missing item is a red row in
the list where you'd normally see it, with **Remove**:

- an env credential under **Credentials → Environment secrets**: "Not in
  your credentials: deleted, or no longer shared with you." The row shows
  the credential's ID when its name is gone;
- a registry credential under **Capabilities → Docker build → Configure**;
- a library skill under **Skills**: "This skill no longer exists in the
  library.";
- a missing SSH key as a red line under the **SSH deploy key** list: pick
  another key or none.

The step's tab gets a red dot, **Save** is disabled, and the footer says
which step to fix ("Fix Credentials to save."). A credential that only isn't
shared with you anymore still exists, so removing it detaches it from this
agent. Instead of removing an item, you can recreate it with the same name
and kind on the Credentials page or the Harness → Skills tab. The create
dialog runs the same check before it closes.

### Toolbox on or off

![Toolbox removed — capabilities in red, Create disabled](images/toolbox-off.png)

Every agent runs from the **agent runtime**, the small image that starts the
pod, its terminal and the agent CLI. The **Toolbox** capability adds the
agent-tools image on top: git, ssh, compilers, package managers, kubectl,
helm, buildctl and the rest. It's on by default.

Turn it off for an agent that should only chat and edit files in
`/workspace`. Capabilities that need the toolbox (Browser, Container
registry, …) turn red with "Needs the toolbox, which is removed". The
Capabilities tab shows a red dot, the Hive preview shows red hexes, and
the footer reads "Fix Capabilities to create." with **Capabilities** as a
clickable link that jumps to that step. The **Create** button is disabled.

code-server, Kubernetes awareness and opencode's terminal work either way.

You can switch the toolbox on or off later with **Edit**. The instance shows
**Restart pending** and the change applies when you restart it.

### Browser and headless browser in task mode

In task mode, the browser section offers two mutually exclusive options:
**Browser** (CDP-only in this mode) and **Browser (headless)** (also CDP-only).
The hostname field is hidden for both — the browser runs as a native
Kubernetes sidecar (init container with `restartPolicy: Always`) and stops
when the Job's main container finishes, which can happen before the pod is
deleted. The agent accesses it via CDP at
`http://127.0.0.1:9222` inside the pod — no Browser Service, noVNC web UI,
Ingress, or public URL is created. The dashboard may still list a Browser tab
while the task pod runs, but there is no Service behind it. Task-mode browser
requires Kubernetes >= 1.29; on older clusters create is rejected with a
version error.

For persistent agents, the **Browser** capability provides a full Chromium
desktop visible in the agent page's Browser tab (and optionally over the
network via its public hostname). The **Browser (headless)** capability is CDP-only with
no web UI — the Browser tab is hidden, and no public URL is created. The
headless browser provides a `browser-headless` skill (with `cdpshot.mjs`)
for tasks and agents that only need to drive a browser programmatically.
Selecting one browser automatically deselects the other.

![Capabilities step with the Browser added (Web UI off); Browser (headless) is in the Add capability picker](images/create-browser-choice.png)

### Volume retention

![Volume retention selector in the Storage part of Advanced](images/volume-retention.png)

**Volume retention**, under **Advanced → Storage** on the Agent step, controls
what AgentHive does to eligible bound PVs before deleting the instance:

- **Delete** (the default): AgentHive leaves the PV reclaim policy unchanged;
  whether backing storage survives PVC deletion depends on the PV and
  StorageClass reclaim behavior. The delete confirmation describes the action
  as permanent.
- **Retain**: AgentHive sets the PV reclaim policy to `Retain` for bound PVs
  backing config, data, workspace, and code-server data. They remain as
  `Released` after instance namespace deletion; BuildKit cache and registry
  volumes are not included.

![Delete confirmation for an instance with Retain](images/volume-retention-delete.png)

You can change it with **Edit** at any time, without a restart, for
example to switch an instance to **Retain** just before deleting it. The k8s
sandbox's own volumes follow the sandbox auto-delete setting on the Harness
page, not this one.

The UI doesn't list or restore retained volumes. Find them with
`kubectl get pv -l agenthive.io/instance=<name>`; see
[Retained volumes](https://github.com/vadimzharov/agenthive/blob/main/docs/architecture.md#retained-volumes) for recovering and
deleting them.

### Hostnames

![Generate default hostname ticked in the Exposure part of Advanced](images/create-hostname.png)

The agent UI's hostname is under **Advanced → Exposure** on the Agent step;
for a capability with a web UI (browser, code-server, terminal), tick its
surface (e.g. **Web UI**) in the capability's **Configure** on the
Capabilities step, then type a **Host** or leave it empty for the default. Default hostnames use the Settings domain:
`hive-<id>-ui` for opencode's web UI, `hive-<id>-tty` for a terminal (Claude
Code's and Codex's main UI, opencode's extra terminal), `hive-<id>-browser`
and `hive-<id>-code`. The dialog previews it with `<id>` in place of the ID,
which is assigned when you click **Create**.

By default a new agent gets **no** public hostname: tick **Generate default
hostname** to get the default, or type your own. If an admin turned on
**Give new agents a public hostname by default** in Settings, an untouched
field gets the default instead, and **Use default** goes back to it after you
type. Without a domain in Settings, there's no default: type a hostname or
leave it empty. Tasks never get one.

**Hostname conflicts:** If the hostname you type collides with an existing
Ingress or HTTPRoute on the cluster (including one managed by another
AgentHive instance), the dialog shows an amber warning listing the conflict.
The save or create is **not** blocked — you can proceed with "Save anyway"
or "Create anyway" — but traffic to that hostname may be routed to the wrong
instance. The same check runs for in-instance duplicates (e.g. `browserHost`
and `codeServerHost` set to the same value). After deployment, conflicting
instances show `Degraded` with the conflict details on the Status tab.

For the full explanation of external URLs, see [External URLs](external-urls.md).

### Field gating for non-admin users

In `auth.mode=local` and `auth.mode=proxy`, non-admin users can't set certain
instance fields by default. An admin controls what's allowed in Settings →
**User field gating**. The gated fields and what a non-admin sees:

- **Hostname overrides:** read-only, "Set by an admin". The user gets the
  ID-derived default hostname.
- **Buildkit** and **Kubernetes sandbox:** shown as "(admin-only)" and
  disabled. The user can still turn them off if they're already on.
- **Images:** the agent image must be the agent type's default (the dialog
  shows it read-only), and the tools image must be the fleet default or one
  from the Harness catalog -- no free-text images.
- **Runtime class:** a dropdown with "default (<class>)" plus the admin's
  allowlist.

If a non-admin sends a request with a gated field set, the API returns `403`
with the field name. In the dialog, the refused field is outlined in red.

In `auth.mode=none` everyone is admin, so field gating has no effect.

## Working with an instance

![Embedded terminal](images/terminal.png)

Click an instance under **Agents** in the sidebar to open it. Persistent
instances open on **TTY**; task-mode instances open on **Output**. Tasks can
show **TTY**, **Bash**, **Browser** (if enabled), and **Status** tabs while
they run. Task jobs run the agent non-interactively without a ttyd service,
so the listed TTY tab cannot connect. Bash works while the pod is running.
The Browser tab can be listed, but task-mode Browser has no Service or web UI.
Once a task succeeds or fails, its pod tabs are disabled because no pod is
running; Status stays available.

- **Output** (task mode only) streams the live task log while it runs and
   shows its complete captured output after it finishes. The log fills the
   remaining tab height so you can see as much output as possible. Task
   instructions appear above the log, collapsed to two lines by default;
   a **Show more** toggle appears when the instructions overflow and
   expands them to a scrollable block (capped at about a third of the tab).
   Short instructions have no toggle. The collapse/expand choice is saved
   in the browser. A summary above the log shows the task's local start
   and finish times, duration and result; timestamps include the time zone
   in their tooltip. Its elapsed counter pauses while the page is hidden.
   It cannot be opened for persistent instances. A **Re-run** button
   appears in the header controls for finished tasks the current user may
   edit. Clicking it opens a dialog prefilled with the task's instructions;
   you can edit them or keep them as-is. Submitting starts a new run: the
   old output is cleared, the task transitions through Running, and the new
   output appears when it finishes. The button hides while the task runs.

![Finished task Output tab with summary bar and Re-run button](images/task-output.png)

![Re-run dialog with instructions prefilled](images/rerun-dialog.png)
- The Agents table and page header use a mode icon beside each instance name:
  a bot for persistent agents and a checklist for one-shot tasks. The task
  tooltip includes its result and available run times. The table also shows a
  compact task timing line under the phase.
- **TTY** is the agent's own terminal (Claude Code and Codex in persistent
  mode; opencode when its optional Terminal capability is enabled), embedded
  with no extra login. Task-mode jobs run the agent non-interactively and
  have no ttyd service, though the dashboard may list a TTY tab while the Job
  runs; that tab cannot connect. In persistent mode, the session keeps
  running when you close the tab, and viewers share the same session.
  In persistent mode, drop files onto the terminal or paste an image to upload
  it to `$AGENTHIVE_UPLOADS_DIR`; the uploaded path is inserted at the prompt after the batch succeeds. The
  shared upload strip shows progress and errors. Clear files you no longer
  need with `rm -rf "$AGENTHIVE_UPLOADS_DIR"/*`.
  Drag selections copy on release, including when the pointer is released
  outside the terminal frame. Use **Copy pane history** in the TTY hint bar
  to copy the tmux scrollback; histories above 8 MiB keep the newest text.
  If clipboard access fails, the history is downloaded as a `.txt` file.
- **Bash** is a shell in the agent container, started in `/workspace`. It
  runs as the agent's user (UID 1000), the same user the agent process
  runs as. It shows an identity banner at startup and uses Bash when
  installed (for example, with the toolbox), otherwise `sh`. In persistent
  mode, drop files or paste images to upload them to `$AGENTHIVE_UPLOADS_DIR`; their paths
  are inserted at the prompt after the batch succeeds. Clear files with
  `rm -rf "$AGENTHIVE_UPLOADS_DIR"/*`. It can connect
  to a running task pod too; after task completion, pod tabs cannot connect.
- **Files** is available for a running persistent instance. Choose Uploads
  for the flat terminal-drop folder, Workspace for files that remain with
  the agent's work, Config for files included in saved configs, or Temp for
  scratch files cleared on restart. Workspace suggests the instance's cloned
  repository folders; a subfolder can also be typed directly. Large files in
  Config need confirmation because they are saved and may change agent
  behavior. Each file reports upload progress and its final path; existing
  files offer Overwrite or Skip. Use Copy path or Insert into terminal after
  upload. The per-file size limit is `uploads.maxFileSize`.
- **Browser** (when enabled) is the Chromium sidecar's desktop in persistent
  mode, the same browser the agent drives over CDP. Task mode has no browser
  web UI or Service; the dashboard may still list a Browser tab while its
  task pod runs, but it has no Service behind it.

  **Pod Security badge.** The agent page shows a shield badge next to the
  instance name indicating the namespace's Pod Security Standard level:
  green for `restricted`, amber for `baseline`, red for `privileged`. The
  tooltip shows the reason. The browser sidecar (full or headless) runs
   under `restricted` PSA and no longer lowers the agent namespace.
   Buildkitd runs in a separate `hive-<id>-build` namespace and does not
   affect the agent namespace's PSA level.

  ![Agent page PSA badge](images/agent-page-psa-badge.png)

  **Privileged buildkit warning.** When this agent's buildkitd actually
  runs privileged, a red banner at the top of the agent page warns
  "buildkitd runs privileged: anyone controlling this agent's builds can
  gain root on the node." The banner follows the mode the agent is
  running with, not the current fleet setting: after the setting changes,
  it stays as it was until you run Update. Agents created before the
  separate build namespace existed count as privileged until updated.
  The New/Edit dialog shows the same red warning in its Docker build
  section when saving would apply the privileged mode.

  ![Agent page privileged buildkit warning](images/agent-page-privileged-warning.png)

  The New/Edit dialog's Hive preview shows which Pod Security level the
  agent's namespace will get, and why, before you save:

  ![Review step — RESTRICTED pod security](images/new-instance-review.png)
- **Status** shows what's going on with the instance, refreshed every few
  seconds:
  - for a Degraded instance, a banner with the reason, a hint when it's a
    workload problem, or hostname conflict details when the degradation is
    due to a host collision;
    known one, and the last lines of a crash-looping container's log (from
    its previous run);
  - for a failed create, which step failed, each repository's clone result
    with git's error, and **Edit & retry** and **Delete** buttons;
  - the latest change's steps, with how long each took, and conditions:
    **Applied** (the instance's settings are applied), **Ready** (its pod,
    or task, is up), and **HostConflict** (a hostname collides with another
    Ingress or HTTPRoute on the cluster);
  - when there are hostname conflicts, a dedicated section lists each
    conflict with the hostname, which field it's on, and the conflicting
    resource (kind, namespace, name, and AgentHive instance name if known);
  - **Pods**: every pod in the instance's namespace, with its conditions and
    each container's state, reason, restarts and image;
  - **Volumes**: the PVCs, with their phase and size;
  - **Recent events** in the namespace (and the sandbox namespace), newest
    first, with a **Warnings only** filter. Kubernetes keeps events for
    about an hour.

  Log lines and events are shown with credentials in URLs removed. Secret
  and environment values are never shown.

![Status tab](images/status.png)

**Open in new tab** opens the instance's own public URL for that view (its
hostname from the create dialog). Use the username shown beside the link and
the matching surface-specific copy button on the Agents page. The Browser tab
has its own **Copy browser password** button (username `admin`).

### Scrolling and copying in the TTY

| To | Do |
|---|---|
| Scroll back through output | Mouse wheel or touchpad. The terminal keeps the last 20,000 lines. Scroll back down to the bottom, or press `q`, to return to the live view. Full-screen views (opencode, some Codex screens) handle the wheel themselves. |
| Copy | Drag across the text. It's copied when you release the mouse. |
| Select exactly what's on screen | **Shift**+drag (**Option**+drag on macOS), then Ctrl+C or Ctrl+Shift+C. |
| Paste | Ctrl+V or Ctrl+Shift+V. |
| Open a URL | Click the link; it opens in a new browser tab. URLs that wrap onto the next line open in full. Only `http:` and `https:` links open; other schemes and URLs with credentials are ignored. OSC 8 hyperlinks (link text that differs from the URL) don't open in the TTY tab, because tmux doesn't pass them through. A `localhost` URL opens on your own machine, not in the agent's pod. |

On the instance's own public URL (**Open in new tab**), a plain drag doesn't
reach your clipboard. Use **Shift**+drag (**Option**+drag on macOS) there.

The **Bash** tab is a plain terminal: select text to copy it, and scroll
with the wheel as usual. Drop files onto the terminal or paste an image
from the clipboard to upload it to `$AGENTHIVE_UPLOADS_DIR`; AgentHive types the uploaded
path at the prompt after the full batch finishes. Uploads are limited to
10 files per batch and 50 MiB per file. They live on the instance's Data
volume, shared with the agent, and can be cleared with `rm -rf "$AGENTHIVE_UPLOADS_DIR"/*`.
Older agents must be updated and restarted before uploads are available.
Switching tabs closes the inactive terminal session (same as the TTY tab).
Click an `http:` or `https:` URL to open it in a new browser tab; other
schemes are rejected.

## Harness {#harness}

![Harness — Capabilities catalog](images/harness.png)

The Harness page has three tabs: **Capabilities**, **Toolbox**, and
**Skills**.

### Capabilities catalog

The **Capabilities** tab shows the capability catalog: a search bar, tier
and source filters, a **Needs attention** toggle with a count, and a **Namespace defaults**
button (admins only). **New capability** is disabled for now: custom
capabilities aren't available yet.

Capabilities are grouped by category (DEV TOOLS, BUILD & SHIP, …). Each
row shows the capability's hex label, display name, tier and source chips,
summary, "Used by N agents", a status pill (Valid, Not In Use, Edited,
Newer built-in, Invalid), and a chevron to open the detail view.

#### Capability detail

![Browser — Overview tab](images/harness-capability-overview.png)

Click a capability to open its detail page. The header shows the hex,
display name, summary, and tier/source/status pills. A breadcrumb
"Capabilities list" navigates back to the catalog. Tabs:

- **Overview**: About (description), What owners set (per-instance settings), and Facts (ID, category, tier, source, hive label, agent types, modes, requires, sidecars, pod security, surfaces, skill, used by).
- **Fleet settings**: image repository/tag, resources, hive label, and capability-specific settings. They apply fleet-wide, when agents are next created or updated.

![Fleet settings tab](images/harness-capability-fleet.png)

  For **Docker build**, the fleet settings include the buildkitd isolation
  mode. Changing it marks every agent with Docker build "Update available";
  run Update (or Update all) to apply it. The modes:
  - **rootless** (recommended): UID 1000, non-privileged, no `hostPID`. A
    **Pod user namespace** toggle (on by default) sets `hostUsers: false` with
    subuid/subgid mapping; it needs Kubernetes >= 1.33 and runtime support.
    Turn it off if buildkitd pods fail with a user-namespace error.
  - **kata**: runs buildkitd in a lightweight VM. It needs a RuntimeClass on
    the cluster, picked from a list. The container is privileged inside the
    VM, but the VM isolates it from the node.
  - **privileged** (escape hatch): a red warning says anyone controlling an
    agent's builds can gain root on the node.

  See [installation.md](installation.md#instance-namespaces-and-buildkit-isolation)
  for the details. The **Kubernetes sandbox** keeps its quota and auto-delete
  setting in its fleet settings too.

- **Skill**: the capability's built-in SKILL.md — name, description, and body (Markdown). Editing the skill tab on an extension marks its definition as Edited.

![Skill tab](images/harness-capability-skill.png)

- **Agents**: list of agents using this capability.
- **Definition** (extensions only): the full capability definition editor.

#### Definition tab (extensions)

![Container registry — Definition tab, Form mode](images/harness-definition.png)

Extensions have a **Definition** tab with a Form / YAML toggle. Form mode
shows collapsible sections: Basics (displayName, shortName, category,
hiveLabel, summary, description) and structured sections (requires,
compatibility, settings, fleetSettings, secrets, chart, namespace, agent)
each edited as JSON. YAML mode shows the full definition as editable YAML.
Both modes edit the same draft.

The **Dry run** section runs server-side validation and shows the result.
**Save definition** persists the changes.

![Edited definition — banner with View diff and Reset](images/harness-definition-edited.png)

When an extension's definition has been edited, an "Edited" pill appears
in the header and a banner reads "This definition has been edited from the
built-in." with **View diff** and **Reset to built-in** buttons.

![Built-in vs. your version diff dialog](images/harness-definition-diff.png)

**View diff** opens the "Built-in vs. your version" dialog: red lines are
your changes (lost on reset), green lines come from the new built-in.
**Reset to built-in** replaces the definition with the built-in version
after confirmation, marking affected agents as "Update available."

Additional status banners:
- **Newer built-in available** (amber): the built-in was updated but your
  edits were kept. Shows View diff and Reset to built-in.
- **Invalid definition** (red): validation failed. Shows "Open definition"
  to jump to the Definition tab.

Status pills in the catalog follow the same priority: Invalid > Newer
built-in > Edited > Not in use > Valid. The "Needs attention" filter shows
only extensions with Invalid or Newer built-in status.

#### Namespace defaults (admins only)

![Namespace defaults dialog](images/harness-namespace-defaults.png)

The **Namespace defaults** button (visible to admins) opens a dialog with
ResourceQuota fields (Pods, CPU requests, Memory requests, Memory limits,
Storage, PVCs) and LimitRange fields (Default CPU request, Default memory
request, Default memory limit). Leave a field empty to use the built-in value,
shown as its placeholder. Fixed constraints are noted: PSA baseline at most,
default-deny NetworkPolicy, no LoadBalancer or NodePort Services. The
dialog shows how many namespaces and capabilities are affected, and that
the Kubernetes sandbox uses its own settings. The footer says "Changing
these marks the affected agents Update available."

### Toolbox

![Toolbox tab — images table and Agent runtime](images/harness-toolbox.png)

The **Toolbox** tab shows the agent-tools images table: Name, Repository,
Tag, Description (shown to owners), Used by (number of agents, or "—" when
none), Default (radio button), and a delete button. An **Add image** button
adds a new row, and **Save** persists the table. The default row is what new
agents get; the New Instance dialog can pick another on the Toolbox row's
**Configure**. Your own toolbox image only needs the `/opt/agent-tools`
layout (see [api/reference/](api/index.md)).

Below the table, **Agent runtime** sets the image every agent pod runs
from (tini, tmux, ttyd, and the CLIs), toolbox or not, and the label of
the Hive map's TOOLS hex. A new runtime image reaches an instance when it's
next created or edited.

### Skills

The **Skills** tab manages custom skills: user-defined SKILL.md files
attachable to individual instances. Each skill has a name, description,
body (Markdown), and optional "Show on the Hive view" with a label (up to
6 characters). The **Used by** column lists agents the skill is attached
to. While it's attached anywhere, its delete button is disabled (hover it to
see why): detach it from those agents first. Changing the Hive view settings
doesn't restart any agent.

The built-in skills that come with a capability aren't on this tab: edit one
on that capability's **Skill** tab.

## Credentials {#credentials}

![Credentials page](images/credentials.png)

Secrets you create once and attach to many instances: SSH deploy keys, env
var bundles (`ANTHROPIC_API_KEY`, `LLM_API_KEY`, `GH_TOKEN`, ...) and
registry logins. Values are never shown again after creation, only the name
and, for env bundles, the variable names.

Use **Edit** to replace credential material. Every field opens empty (stored
values are never shown) and blank fields keep the stored value. SSH key fields
show what you type as plain text, so you can check a pasted key; registry
username/password are masked while typing. Registry username and password must be replaced together. Env bundles
use key/value rows: existing values remain hidden and unchanged until typed
over, removing a row removes that key, and pasted `KEY=VALUE` lines split at
the first `=`. Editing saves the library value only. Attached instances show an
available update; apply their normal Update to copy the new value, then restart
when the instance reports one is pending.

### Credentials in multi-user mode

In `auth.mode=local` and `auth.mode=proxy`, credentials are personal by
default. The table has an **Access** column (Personal / Shared); admins
also get an **Owner** column.

![Admin credentials with Owner and Access columns](images/admin-credentials.png)

**Non-admin users** see only their own credentials plus any shared with
them. Shared credentials can't be edited — only an admin can change them.

![Non-admin credentials view](images/alice-credentials.png)

**Sharing:** Admins can share their own or unowned credentials with all
users using the **Share** button. A confirmation dialog warns that sharing
discloses the credential's value to every user who attaches it. **Unshare**
stops other users from attaching it; instances that already have it keep it,
and their agents still have the value, so rotate the credential to revoke it.

When you edit an instance with an attached credential that isn't in your list,
the dialog shows it as "not in your credentials (deleted, or no longer shared
with you)". A credential that was only unshared stays attached and keeps
working; a deleted one makes saving fail until you uncheck it.

![Edit dialog — a credential that's no longer shared with you](images/alice-edit-unshared-credential.png)

In `auth.mode=none` there's no Owner column and no Share button.

The **Used by** column lists the agents each credential is attached to. While
it's attached to any, **Delete** is disabled (hover it to see which agents):
detach it from each one with **Edit** first.

## API keys

The **API keys** page is available in `auth.mode=local` and `auth.mode=proxy`
(both for admins and non-admin users). In `auth.mode=none` the page is hidden
and API key routes return 404.

**Create** generates a new key. The bearer token (`ahk_<id>_<secret>`) is
shown **once** in the create dialog and is never returned by the API again.
The key has a mandatory expiry (default 30 days, maximum 90 days, admin
configurable on the Settings page). A maximum of 10 active keys per user is
enforced.

**Scopes:** each key is either `full` (same rights as the owning user) or
`read-only` (GET-only on an allowlisted set of routes; sensitive settings
like `k8s-sandbox` are excluded).

**Revoke** removes a key immediately. Revocation requires session or proxy
auth — you cannot revoke a key using that key itself. Non-admins can only
revoke their own keys.

**Auth mode binding.** A key only authenticates when the owner's subject
belongs to the current identity namespace (`local:` in local mode,
`header:` in proxy sharedSecret, `jwt:<issuer>#…` in proxy jwt). Switching
`auth.mode`, changing proxy `trust`, or changing the JWT issuer marks all
keys as `inactive` (they return 401 on use). Inactive keys appear in the
list with that status.

**`lastUsed` cadence.** The `lastUsedAt` field is updated at most once per
hour, so it is approximate and cannot serve as an exact audit trail. For
precise audit logging, use the AgentHive audit log.

See [security.md](security.md#api-key-threat-model) for the full threat
model.

## Repositories

![Repositories page](images/repositories.png)

A per-user list of git repositories (SSH URL, display name, default branch)
that the create dialog's **Repository** section offers.

### Repositories in multi-user mode

In `auth.mode=local` and `auth.mode=proxy`, repositories follow the same
ownership model as credentials: personal by default, with an **Access**
column and, for admins, an **Owner** column. Admins can share admin-owned or unowned
repositories with all users using **Share** / **Unshare**. Non-admin users
see their own plus shared repositories. Access keys stay in Credentials,
and users also need access to a matching SSH credential to clone a shared
repository.

The **Used by** column lists the agents that were created with each
repository (matched by URL). Deleting a repository is always allowed and
doesn't affect those agents: each keeps its own copy of the URL and its
cloned workspace. The delete confirmation names them.

## Saved configs {#saved-configs}

This page lists config backups saved from running instances. Claude Code and
Codex backups include login and session history; opencode backups include
config files only (such as agents, commands, plugins and themes), without
login or session history. In the create dialog, choose **Start from a saved
config** to restore one into a new persistent instance of the same agent type.
The snapshot is applied once at creation.
**Access files** opens a terminal on a temporary copy of the files, so you can
inspect or edit them. Then **Save changes**, **Save as** a new saved config,
or **Discard**.

### Saved configs in multi-user mode

In `auth.mode=local` and `auth.mode=proxy`, saved configs are personal and
can't be shared. Non-admin users see only their own. Admins see all saved
configs, including an **Owner** column. "Save config" always saves as the
current user, even when done from another user's instance (admins only).

![Admin saved configs with Owner column](images/admin-saved-configs.png)

![Non-admin saved configs view](images/alice-saved-configs.png)

## Settings {#settings}

![Settings page](images/settings.png)

Fleet-wide settings:

- **Agent images** and **Agent resources**: defaults per agent type.
- **Storage**: the StorageClass for new instances' volumes.
- **Domain**: new instances get their default hostnames on it
  (`hive-<id>-ui.<domain>` and so on).
- **Routing**: whether instance URLs use Gateway API HTTPRoutes (and which
  Gateway) or Ingress, plus extra labels and annotations for every route.
- **LLM gateway endpoints**: named LLM gateways (LiteLLM or any
  OpenAI/Anthropic-compatible proxy) the create dialog can fill in.
- **User field gating** (admin only): controls which instance fields
  non-admin users may set. Toggles for hostname overrides, buildkit, and
  the k8s sandbox. A runtime-class allowlist with a default. All switches
  default to off — non-admins can only use defaults and de-escalate
  existing gated fields until an admin turns them on.
- **Owners**: every identity that owns agents, credentials, repositories
  or saved configs, with counts, and the name/email it last signed in
  with. Identities nobody can sign in as under the current `auth.mode`
  are marked. **Move to…** moves everything one identity owns to another
  (preview first) -- the step after switching `auth.mode`, see
  [installation.md](installation.md#switching-authmode-on-an-existing-install).

Changes to defaults affect new instances. Routing, sandbox quota and
capability images reach an existing instance on its next edit.
