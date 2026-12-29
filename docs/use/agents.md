# Agents and the Hive view

The **Agents** page lists your agents. Switch between the **Table** and the
**Hive** view with the toggle at the top. Click **New instance** to create
one; see [Create an agent](create-agent.md).

![Agents table](../images/agents.png)

When an agent quota applies, the page shows your usage as **N / M agents**
near **New instance**. A zero limit shows **0 / 0 agents: you can't create
agents**. The count refreshes with the agent list. If usage is at the limit,
creating an agent is rejected with the server's quota message.

## Agents table

Each row is one agent. Every agent runs in its own Kubernetes namespace,
`hive-<id>`, shown under the agent's name. Click the name to open the
[agent's page](agent-page.md), the same page its sidebar entry opens. A
mode icon beside the name tells agents apart: a bot for persistent agents,
a checklist for one-shot tasks. Each row also shows the agent type, the
live [phase](#phase-badge), the public URLs and actions. When agents restored
without their namespace are present, the **Not deployed** checkbox shows their
count and filters the list to those agents. This filter combines with search,
tags, owner, and other filters.

When metrics are enabled and available, the table adds **CPU · last hour**
and **Memory · now / limit** cells. CPU shows a sparkline and the latest
usage for the agent container. Memory shows its working set against its
container limit; the bar turns amber at 90% or more. If the container has no
memory limit, only its current value appears. Stopped and finished agents
show a dash. Task-mode agents also show a dash, including while their task pod
is running, because the list cells summarize the persistent agent container
only. Select either usage cell to open the agent's Metrics tab. These
cells disappear when metrics are disabled or unavailable. Metrics are
collected at the configured interval. For details, see the
[API guide](../api/guides/working-with-agents.md#agent-metrics).

![Agents table with CPU and memory columns](../images/agents-metrics.png)

### Tags and filters

The **Filter agents** panel sits above the agent list and has a **Search**
field for agent names, plus multi-select lists for **Capabilities**,
**Agent type**, **Owner** (admins only) and **Other tags**. Each list shows
the available values from the agents you can see, with a count per value.
Click a list to open its options; check one or more to filter. The trigger
shows "All …" when nothing is selected, the single label when one is chosen,
or "N selected" for multiple.

**Matching rule:** within one list, values are combined with **OR** (an agent
matching any of them passes); across different lists, values are combined
with **AND** (an agent must match every list that has selections). For
example, selecting "Browser" under Capabilities and "opencode" under Agent
type shows only opencode agents that have the Browser capability.

The **Active filters** row shows chips for every active selection (search
query, tag choices, owner). Click the × on a chip to remove it, or
**Clear filters** to reset everything.

User tags appear as chips on table rows. Click a chip to add that tag to the
filter; it will appear in the **Other tags** list and in **Active filters**.
In the Hive view, hover an agent's center to see its user tags in the
tooltip; the map does not show tag chips. System tags (capabilities, agent
type, mode, parent) are available in their respective lists. The lists and
counts include only agents visible to you.

The selected tags and name search are reflected in the page URL
(`?tag=cap:browser&tag=team:a&q=name`) and saved in the browser, so you can
return to a filtered view or share its URL. The **Running** switch and
**Show finished tasks** control remain separate filters that narrow the
results further. To add or edit user tags, open the agent's edit dialog. See
[Tags](../reference/agent-options.md#tags).

![The Agents table filtered by the tag team:payments: two agents match, each showing its tag chips](../images/agents-tag-filter.png)

### Parent and child agents

Agents created by another agent appear grouped beneath their parent, with
a child marker. The same relationship is shown in the **Hive** view. A
child can also appear without its parent in the current filtered list; the
table then shows it as a root row.

![Two children grouped under their parent, each marked "created by orchestrator"; the protected child shows a lock and a disabled Delete](../images/access-table.png)

Deleting a parent opens a confirmation that lists its children. Any child
with deletion protection is named in the dialog and disables the Delete
button. Turn off protection for those children first, or delete them
separately.

![Deleting a parent: the dialog lists its children, names the protected one, and Delete is disabled](../images/access-delete-parent.png)

### Connections panel

Each row has a **Connections** button (plug icon) that opens a panel. The
agent page header has the same button, visible on every tab.
listing only that agent's available connections: **Terminal**, **Web UI**
(opencode), **Browser**, **code-server IDE**, **Web share**, and any other
URL-bearing capability. Each line has three actions: **Open** (opens the
URL in a new tab), **Copy URL** (copies the URL to the clipboard), and
**Copy password** (copies the password; only shown when the connection uses
password authentication). The username is available in the button's
accessible label and tooltip (e.g., "Copy terminal password (user:
admin)"). A connection without password authentication omits that action.

The button is disabled, with the reason in its tooltip, whenever none of
the agent's connections can answer: "No connections: start the agent"
while the agent is stopped or stopping, "No connections yet: the agent is
still starting" while it's being created, updated or started, "No
connections: the agent is being deleted", and "No connections: the agent
has no URLs yet" for a running agent without any URL. A stopped agent
keeps its URLs, so they come back as soon as it starts.

The image isn't in the table; see it in the edit dialog. [External
URLs](external-urls.md) explains where these URLs come from.

### Row actions

Each row has a primary action (**Stop** / **Start** for persistent agents,
**View output** for task agents), an icon-only **Edit** button, and a **⋯**
menu with additional actions:

- **Run task…** (persistent agents) queues a task on the agent. See
  [Tasks on persistent agents](tasks.md#tasks-on-persistent-agents).
  Disabled while the agent is stopped.
- **Save config** saves a snapshot of the agent's config to start future
  agents from. Claude Code, Codex and pi snapshots include login and session
  history; opencode snapshots include config files only. See
  [Saved configs](credentials.md#saved-configs). Disabled while the agent
  is stopped.
- **Change owner** (admins only) transfers the agent to another user, with
   suggestions for known owners and free text for any subject.
- **Restart agent** (web agents only) restarts only the agent process
   without replacing the pod. Your terminal tab and session are
   preserved. If a task is running, it is cancelled; queued tasks stay
   queued. Falls back to a full pod restart for agents created before this
   feature was added — update the agent once to enable quick restarts.
- **Delete** removes the agent **and its namespace, including all
  volumes**, unless the agent's
  [volume retention](../reference/agent-options.md#volume-retention) is **Retain**.
  You have to confirm; the confirmation says which of the two will happen.
  Disabled when deletion protection is on.

The **Connections** panel's password actions fetch only the selected
password on click. Passwords are not the values of your
[credentials](credentials.md), which are never shown.

**Deletion protection**, on the agent page or in **Edit**, blocks
deleting the agent from the UI or the API until you turn it off.
Protected agents show a lock in the table, and their Delete is disabled
with an explanation.

In a multi-user install you see only your own agents. Admins see everyone's,
with the owner under each name and an owner filter; see
[Users and access](../admin/users-and-access.md#owners-and-visibility).

## Phase badge

The phase badge says where an agent is:

| Phase | Meaning |
|---|---|
| **Provisioning** | Being created, or its new pod is still starting (a volume binding, an image pulling) for up to 5 minutes. |
| **Stopping** / **Starting** | Stop or start is being applied. |
| **Backing up** | The agent is stopped while its encrypted backup file downloads. Its terminal, browser and IDE connections are unavailable until the download ends. |
| **Stopped** | A persistent agent has been scaled down; its stored data is retained. |
| **Updating** | An edit is saved and being applied. |
| **Running** | Up (for a task: still running). |
| **Degraded** | Not up: a container is crash-looping or failed, its image can't be pulled, the pod still isn't running after 5 minutes (e.g. no node can fit it), or the last edit failed to apply. The reason line says which. |
| **Failed** | Creating it failed (or, for a task, the task failed). |
| **Succeeded** | A task that finished successfully (only appears for task agents). |
| **Deleting** | Being deleted; it disappears from the list when it's gone. |
| **Not deployed** | Restored from a backup without its agent namespace. Start creates it again with empty volumes; repositories are cloned again. |
| **On hold** | A restored agent is waiting for an administrator to resolve a restore issue. Only Delete is available. |

For a finished task agent, a handoff badge appears next to the phase badge
in the Agents table, on the agent page, and in the Output tab's summary bar.
It shows the outcome when the agent submitted a handoff (e.g. "completed",
"partial", "failed"), or "no handoff" / "invalid" when it did not.

While a task agent is starting, its table line shows the startup progress
and pod age. If a startup container has been running for more than five
minutes, the line names it and shows a warning. See [Tasks](tasks.md) for
what this looks like.

![A task agent still starting: its toolbox image can't be pulled, so the line shows the waiting init container and "starting · init 3/4"](../images/agents-task-starting.png)

Under the badge, a line says what's going on:

- While a change is being applied: a progress bar, the step count, the time
  since it started, and the current step, e.g. *Workloads ready: starting:
  buildkitd 0/1 ready (ContainerCreating)* while buildkitd starts, or
  *Workloads ready: starting: agent pod Unschedulable: …* while the volume
  binds.
- When an agent is **Degraded** or **Failed**: the reason, taken from the
  pod, e.g. *agent: CrashLoopBackOff (6 restarts, last exit 1)*,
  *agent: ImagePullBackOff (image node:does-not-exist)*, or, for a create
  whose clone failed, *clone git@github.com:acme/api.git: Permission denied
  (publickey).*

Click the badge or that line to open the agent's
[Status tab](agent-page.md#status) with the full picture.
For help interpreting a phase or its reason, see
[Troubleshooting](../reference/troubleshooting.md#an-agent-stays-in-provisioning-or-becomes-degraded).

When an agent has an open question waiting for an answer, an amber
**Asks you something** mark appears next to the phase badge. Click it to
go to the [Chat](chat.md) page filtered to that agent.

## Stopping and starting agents

**Settings may be out of date** appears when a restored agent's settings differ
from the current installation. Hover the label to read the reason; the agent's
next edit applies the current settings.

Start a **Not deployed** agent with **Start** in its row or on its page. It
starts with empty volumes, and repositories are cloned again. A task agent's
confirmation explains that starting it runs the task again from the beginning.
If AgentHive cannot deploy it, the server's reason is shown in the confirmation.

Stop a persistent agent with **Stop** in its table row. The confirmation
lists the workloads that will be scaled down, and any
[tasks](tasks.md#tasks-on-persistent-agents) it will cancel: the running
task and all queued ones. Stopped agents show a **Stopped** badge, and the
Hive view draws them grey and faded.

To start it again, use **Start agent** on the agent page; the page explains
that the workspace, config and credentials are kept. TTY, Bash and Browser
are unavailable while the agent is stopped, and Save config is disabled.
Starting applies the current chart. Tasks cancelled by Stop are not
resumed.

### Not deployed agents

An agent in the **Not deployed** phase was restored from an AgentHive
backup without its namespace. Its volumes were not in that backup. Choose
**Start** to deploy it:

- **Start with empty volumes** — the repositories are cloned again.
  Sign-ins, sessions and work in progress are gone.
- **Fill the volumes from a backup file** — choose a backup file made with
  **Back up…** for this agent. The preview shows the volumes and settings
  from the file, with **Also restore the agent's settings** off by default.

Both choices are on the agent's page. To roll back a deployed agent from a
backup file, use **Restore from backup…** in the agent page's menu; see
[Restore from a backup](agent-page.md#restore-from-a-backup).

## Staying up to date

The Agents table, the Hive view and the sidebar's list of agents refresh by
themselves, with no need to reload the page:

- every **5 seconds** normally;
- every **2 seconds** while any agent is being created, updated, deleted or
  restarted, so progress shows as it happens. A running task alone doesn't
  speed it up: tasks take a long time, and the 5-second refresh still
  catches when one finishes.

After you create, edit, delete or restart an agent, the list refreshes
right away instead of waiting for the next tick. Refreshes never overlap: a
refresh asked for while one is in progress runs as soon as it's done.

While the browser tab is hidden (another tab in front, the window
minimized), refreshing pauses. When you come back to the tab or the window,
the list refreshes at once and the regular refresh resumes.

If AgentHive can't be reached for a while, the page keeps showing the last
list it got and keeps trying; it catches up when the connection is back.

### Restart pending

An amber **Restart pending** badge means an edit changed something the
running pod only reads at startup. After editing from the Agents list or
the agent page, saving opens the restart confirmation. The
confirmation lists what hasn't been applied yet and explains that the agent
pod and its terminal session will be replaced while workspace files are
kept. Choose **Cancel** to leave the agent running, or **Restart now** to
apply the changes. Restarting a running agent is always your choice.

If a task is running, the confirmation names it and warns that restarting
cancels it. Queued tasks stay queued and run after the restarted pod is
ready.

The one exception is a pod that never started: a bad image tag, a broken
setting, or resources no node can fit. If you save a fix for such an agent,
AgentHive restarts its stuck pod right away, and the Agents page shows a
blue notice: *Saved "name". Restarted its stuck pod to apply the update*,
followed by the pod and the reason. A pod that is up and Ready still waits
for you to click **Restart pending**.

### Update available

When AgentHive's chart or fleet settings change, existing agents show an
**Update available** indicator. Clicking it opens a dialog with the diff of
what will change. Common reasons:

- **rendered by an older AgentHive**: the agent was last rendered by a
  previous AgentHive version;
- **agent definition changed**: its definition was edited or reset, or its
  CLI version pin changed. Update applies the definition to the agent;
- **agent resources**: the effective CPU or memory request or limit changed
  for this definition. Agents whose own values override the changed defaults
  are unaffected. Agents rendered before resource fingerprints were introduced
  begin tracking fleet resource changes after their next re-render;
- **buildkit isolation**: the fleet's buildkit isolation mode changed on
  the Harness page;
- **buildkit certificate expires soon**: the mTLS certificate for buildkitd
  is approaching expiry and will be rotated;
- **node scheduling**: the agent's rendered node selector or tolerations
  differ from the current effective values. For example, when an admin
  turns off node scheduling, **Update** removes any saved selector and
  tolerations;
- **Volumes need migrating to v0.7.0**: use **Update** to move this agent's
  volumes to the v0.7.0 layout. After the update, the agent shows
  **Restart pending**; its pod keeps running until you restart it.
- capability image, resource, or routing changes.

An npm-installed CLI version change is included in the definition update.
The CLI package is installed at the next agent start; a task agent downloads
it for each run.

### Skills outdated

![The update dialog showing what changed in a skill](../images/skills-outdated-dialog.png)

When a custom skill attached to an agent is edited on the Harness page, a
purple **Skills outdated** badge appears for agents using that skill. Click
the badge in the Agents table or on the agent's page to open the update
dialog. It shows a diff for each changed skill; choose **Update** to apply
the library versions. **Update all** also includes agents whose only pending
change is an outdated skill.

Applying a skill content change does not require a restart. The new skill
usually appears within about a minute; Claude Code and opencode reload skill
files automatically. If a Codex agent doesn't pick up the change, restart it. Attaching or removing a skill changes
the agent's configuration and still shows **Restart pending**.

### Update all results

After **Update all** finishes, the dialog shows **Agents updated** or
**Update finished with errors**, with counts for updated, skipped and failed
agents. Each row gives that agent's result and, for skipped or failed
agents, the reason. The list is a snapshot from when the dialog opened.
Choose **Close** to dismiss the results; reopening **Update all** starts
with the confirmation list again.

![Update all results, with two agents updated and one failed because its credential was deleted](../images/update-all-results.png)

## Hive view

![Hive view](../images/hive.png)

**Hive** shows the same agents as a map: each agent in the middle, with its
enabled capabilities around it in the order shown on the Capabilities tab
(toolbox, terminal, registry, Kubernetes awareness, browser, IDE, ...).
Each capability hex uses its Hive label from Settings. For example,
**SHARE** marks Web share. The **TOOLS** hex means the agent has the toolbox;
hover it to see which image. An agent without a TOOLS hex runs without a
toolbox (see
[Agent tools (toolbox)](capabilities/toolbox.md)). Admins
can change the hex labels on the Harness page. Hover the agent in the
middle for its name, type and phase, with a second line for the step in
progress or the reason it's Degraded or Failed.

The map keeps the same layout across refreshes. Clusters move only when an
agent is added or removed (or the window is resized). Empty capability
slots are left out, so clusters with fewer capabilities stay compact. Each
cluster also has the agent's full name and current status below it.

Clusters shrink as more agents join, down to 60% of their original size. If
the map gets too crowded at that size, it grows beyond the window. Drag or
scroll to pan around the map; choose **Fit to view** to zoom out until every
agent is visible.

Custom skills can appear on the map too. When a skill has **Show on the Hive
view** on (Harness → Skills), every agent it's attached to shows an extra,
outlined hex with the skill's label after its capability hexes, in the
order the skills are attached to the agent. A purple
border means that agent runs an older version of the skill; use its
**Skills outdated** badge to review and apply the new version. Hover a skill
hex to see the skill's name and description. An agent has room for 18 hexes around it. If it has more
capabilities and skills than that, the last hex shows **+N** and its
tooltip lists the rest.

The create and edit dialog shows a small preview of the same map for one agent.
While you edit, hexes you add have a **+** and hexes you remove have a **−**.
Below the preview are the Pod Security level and the number of attached
credentials.

Use the mouse wheel to zoom toward the pointer, or hold **Ctrl** (or **⌘** on
macOS) while scrolling. Pinch on a trackpad to zoom, and use a two-finger
swipe to pan the map. Zoom ranges from 30% to 400%; once it reaches either
limit, scrolling continues the page. Drag to pan the map. A drag does not open
an agent, while a click does. The bottom-right controls are **Zoom in**,
**Zoom out** and **Fit to view**; the last returns the map to 100% and its
starting position.

Task agents show a **TASK** pill below the agent label, and finished tasks
are dimmed; see [Tasks](tasks.md#task-agents). A running task on a
persistent agent shows as a chip on the hub; see
[Tasks on persistent agents](tasks.md#tasks-on-persistent-agents).
When agents have parent-child relationships, the Hive map draws a dashed
line from each parent to its child and labels the child relationship.

![Hive view: dashed lines link the parent to its two children, each labeled "child of orchestrator"](../images/access-hive.png)
