# Work with an agent

An agent's page is where you talk to it. Its terminal is right there, and it
works like the one on your own computer: type to the agent, paste a screenshot,
drop in files, copy what it prints. Close the page and the agent keeps working.

To open it, click the agent under **Agents** in the sidebar, or its name in the
[Agents table](agents.md).

![An agent's page with opencode running in the TTY tab](../images/terminal.png)

The tabs across the top show different views of the same agent:

| Tab | What it's for |
|---|---|
| [**TTY**](#tty) | Talk to the agent in its own terminal. |
| [**Bash**](#bash) | Run commands yourself, in a shell next to the agent. |
| [**Files**](#files) | Upload files to the agent's workspace, config or other folders. |
| [**Browser**](#browser) | Watch and use the browser the agent drives, when the Browser capability is on. |
| [**IDE**](#ide) | Work in the agent's code-server IDE, when the code-server capability is on. |
| **Chat** | Give the agent something to do, and answer its questions. Only with the [Chat capability](capabilities/chat.md), and only for the owner. See [Chat](chat.md). |
| **Tasks** | Queue work for the agent and read the results. See [Tasks on persistent agents](tasks.md#tasks-on-persistent-agents). |
| **Web share** | View pages and files the agent has shared. See [Share pages and files](external-urls.md#share-pages-and-files). Appears when the Web share capability is on. |
| [**Status**](#status) | See what's going on with the agent, and why if something is wrong. |
| [**Metrics**](#metrics) | See CPU and memory history, when an admin has turned metrics on. |
| [**Network**](#network) | See where the agent can connect. |

**Task agents** open on an **Output** tab instead, with the task's log and
result. They have no **Files** or **Tasks** tab. See
[Output tab](tasks.md#output-tab).

TTY, Bash, Files and Browser load once the agent's pod is ready. They keep
working if one of its capabilities has a problem; the **Status** tab shows
what's wrong.

The header shows compact badges for owner, privileged BuildKit and a running
task when those apply. Hover or focus a badge to read its full warning. The
Kubernetes namespace is in the agent name's tooltip and on **Status**.

On **TTY**, **Bash**, **Browser** and **IDE**, choose **Focus** to hide the
sidebar, header and terminal controls so the workspace fills the window. The
small pill in the top-right corner shows the agent name and **Exit**. It
fades after two seconds and becomes solid when you move the pointer near it or focus it
with the keyboard. A warning dot stays visible; hover or focus it for the
warning. Focus mode is remembered in this browser. Pressing **Esc** does not
exit focus mode, so terminal applications can use that key normally.

![Focus mode: the terminal fills the window, with the agent's name and Exit in the top-right corner](../images/agent-page-focus.png)

## TTY

**TTY** is the agent's own terminal: Claude Code, Codex and pi in
persistent mode, and opencode when its optional Terminal capability is on.
The session
keeps running when you close the tab, and everyone who opens it shares the
same session.

It works like a terminal on your own computer:

- **Copy and paste text.** Select text with the mouse to copy it, and
  paste with Ctrl+V. **Copy pane history** copies everything the terminal
  has shown. See [Scrolling and copying in the TTY](#scrolling-and-copying-in-the-tty).
- **Give the agent files.** Drop files onto the terminal, or paste a
  screenshot, and AgentHive uploads them to the agent and types their
  paths at the prompt, so you can tell the agent "look at this". See
  [Uploading files](#uploading-files).
- **Open links.** Click a URL the agent prints to open it in a new browser
  tab.

opencode's own web UI isn't embedded; open it from the **WEB UI** column of
the Agents table.

Persistent opencode agents start in `/workspace`, or in the cloned
repository's subdirectory when the agent has exactly one repository, the same
as Claude Code, Codex and pi. Agents created before v0.7.1 switch on their next
Update and restart. If such an agent has a repository, opencode opens a new
project for that directory, and sessions from before the update stay in the
`/` project: pick `/` in opencode's project switcher to find them. Agents
without a repository keep listing their earlier sessions.

### Scrolling and copying in the TTY

| To | Do |
|---|---|
| Scroll back through output | Mouse wheel or touchpad. The terminal keeps the last 20,000 lines. Scroll back down to the bottom, or press `q`, to return to the live view. Full-screen views (opencode, some Codex screens) handle the wheel themselves. |
| Copy | Drag across the text. It's copied when you release the mouse, even if you release it outside the terminal. |
| Copy the whole history | **Copy pane history** in the TTY session row copies the tmux scrollback. Histories above 8 MiB keep the newest text. If clipboard access fails, the history downloads as a `.txt` file. The **?** button shows the hint. |
| Select exactly what's on screen | **Shift**+drag (**Option**+drag on macOS), then Ctrl+C or Ctrl+Shift+C. |
| Paste | Ctrl+V or Ctrl+Shift+V. |
| Open a URL | Click the link; it opens in a new browser tab. URLs that wrap onto the next line open in full. Only `http:` and `https:` links open; other schemes and URLs with credentials are ignored. OSC 8 hyperlinks (link text that differs from the URL) open the same way. Agents created before v0.6.7 need **Update** and a restart first. A `localhost` URL opens on your own machine, not in the agent's pod. |

On the agent's own public URL (**Open in new tab**), a plain drag doesn't
reach your clipboard. Use **Shift**+drag (**Option**+drag on macOS) there.

### Terminal tabs

The TTY has a tab strip with up to four terminals. **agent** is the default
tab and is always there: if it's ended, it's re-created the next time you
connect. Click **+** to add another tab, each running its own copy of the
agent in the same workspace; **+** is disabled at four tabs. Closing a tab
(**×**) asks for confirmation, then ends the agent running in it. For
opencode, every tab uses the server connection syntax for the agent's CLI
version (`opencode attach` on v1 or `opencode --server` on v2, selected at
startup), so the tabs share sessions with the web UI. Unknown version output
uses the v2 command.

The agent page remembers which terminal tab was open **per agent**. When you
return to an agent, it opens the tab you left on. If that tab no longer
exists (it was closed, or the pod restarted), the **agent** tab opens
instead.

![The TTY tab strip: the default agent tab, a second tab named review, and +](../images/terminal-tabs.png)

All tabs share the agent's container, including its memory limit. If the
container runs out of memory, Kubernetes may stop it and every tab ends; see
[Every terminal tab ended at once](../reference/troubleshooting.md#every-terminal-tab-ended-at-once).

### tmux sessions

Each TTY tab runs inside a tmux session. The **agent** tab and any extra tabs
created with **+** each have their own tmux session with the same name as the
tab, running a separate copy of the agent's terminal command. They share the
same tmux server and workspace. The Bash tab is **not** inside tmux — it is a
plain shell opened directly in the container. Tmux sessions live only as long
as the pod; they end when the agent restarts or the pod is deleted.

**Creating and switching sessions.** The tmux prefix is `Ctrl+b`. Use it to
create a named session from inside a TTY tab:

| To | Do |
|---|---|
| Create a named session (e.g. `notes`) | `Ctrl+b` then `:` then `new-session -s notes` — starts a shell (tmux's default command, not the agent) |
| Create from the Bash tab | `tmux new-session -d -s notes` |
| List and switch sessions | `Ctrl+b` then `s` (session tree, pick with arrow keys and Enter) |
| Previous / next session | `Ctrl+b` then `(` / `)` |
| Return to the agent | `Ctrl+b` then `s`, pick `agent` (or the tab's own name) |

**Creating a session yourself versus using +.** The TTY tab strip lists tmux
sessions, so a session you create with a valid name (up to 32 lowercase
letters, digits and dashes, not starting with a dash) appears as a tab the
next time you open the TTY, and counts toward the four-tab limit.
Switching sessions inside a tab (`Ctrl+b` then `s`) changes only what that
browser window sees — another browser on the same tab still shows its own
session. Closing a tab (**×**) kills its tmux session and whatever runs in
it. Pressing `Ctrl+b` then `d` (detach) inside a TTY tab ends the terminal
display in that browser; reload the tab to reattach.

## Uploading files

On a persistent agent, drop files onto the TTY or Bash terminal, or paste
an image from the clipboard, to upload it to the agent. When the whole
batch has uploaded, AgentHive types the uploaded paths at the prompt. An
upload strip shows progress and errors.

**Leaving the page cancels in-progress uploads.** When you navigate to
another agent or another page, any upload still running is cancelled: files
that finished uploading before you left stay on the agent's Data volume,
and files still in progress or queued are not uploaded. The upload
progress banner is local to that agent's page and won't appear on other
agents' pages or when you return later.

Uploaded files go to a fixed folder, the same for every agent of a type:

| Agent | Upload folder |
|---|---|
| Claude Code | `/home/claude/.cache/agenthive-uploads` |
| Codex CLI | `/home/codex/.cache/agenthive-uploads` |
| pi | `/home/pi/.cache/agenthive-uploads` |
| opencode | `/home/opencode/.local/share/opencode/agenthive-uploads` |

Inside the agent, `$AGENTHIVE_UPLOADS_DIR` always points to it, and the
agent's built-in instructions tell it where to look. The folder is on the
agent's Data volume, so files survive restarts.

You can upload up to 10 files at a time, each up to 50 MiB unless your
admin changed the limit. Clear files you no longer need with
`rm -rf "$AGENTHIVE_UPLOADS_DIR"/*` in the Bash tab.

Use the **Files** tab to put files anywhere other than the uploads folder.

## Bash

**Bash** is a shell in the agent container, started in `/workspace`. It
runs as the agent's user (UID 1000), the same user the agent process runs
as. It shows an identity banner at startup and uses Bash when it's
installed (for example, with the toolbox), otherwise `sh`.

It's a plain terminal: select text to copy it, and scroll with the wheel as
usual. You can upload files here the same way as on the TTY tab. Click an
`http:` or `https:` URL to open it in a new browser tab; other schemes are
rejected. Switching tabs closes the inactive terminal session, the same as
on the TTY tab.

## Files

![The Files tab with its four destinations](../images/agent-page-files.png)

The **Files** tab is available on persistent agents. Choose where each file
goes:

| Destination | Use it for |
|---|---|
| **Uploads** | Files you want the agent to find in its usual uploads folder. This folder is flat, so it has no subfolders. |
| **Workspace** | Project files. The tab suggests folders for cloned repositories, or you can enter a subfolder. |
| **Config** | Agent settings and other config files. These files are included in saved configs and can affect how the agent behaves. Files larger than 5 MiB need **Upload anyway** confirmation. |
| **Temp** | Scratch files in `/tmp`; they are cleared when the agent restarts. |

Each destination remembers its own subfolder. Drop or paste files into the
tab, or choose them from your computer. After an upload, use **Copy path**
to copy its location or **Insert into terminal** to put the path in the TTY
or Bash prompt. If a file with the same name is already there, choose
**Overwrite** or **Skip**.

## Browser

![The Browser tab with noVNC's Clipboard panel open, after pasting a URL into the remote address bar](../images/agent-page-browser.png)

With the **Browser** capability on, the **Browser** tab shows the desktop
of the agent's Chromium browser over VNC (a remote desktop, in your own
browser through noVNC). It's the same browser the agent controls from
code, so you can watch what the agent does in it, and click and type in
it yourself, for example to sign in to a site for the agent.

**Copy and paste.** Your computer's clipboard and the remote browser's
clipboard are separate, so text goes through noVNC's clipboard panel:

1. Open the noVNC control bar with the small tab on the left edge of the
   Browser tab, and choose **Clipboard**.
2. **To paste into the browser:** paste your text into the clipboard box,
   then click into the remote browser and press Ctrl+V.
3. **To copy out of the browser:** copy the text in the remote browser
   with Ctrl+C, or just select it with the mouse (drag across it, or
   double-click a word). It appears in the clipboard box, where you can
   select and copy it.

The browser also has its own public URL if you gave it one, with its own
**Copy browser password** button (username `admin`). The **Browser
(headless)** capability has no desktop, so the tab is hidden. See
[Browser choice](capabilities/browser.md).

## IDE

With the code-server capability on, the **IDE** tab is always available on a
persistent agent. When the IDE uses AgentHive sign-in and its external URL can
be framed from AgentHive's main address, the tab opens the IDE here. Use
**Open in new tab** to open the same IDE separately. The IDE stays open while
you switch between tabs on this agent; leaving the agent page or stopping the
agent closes it.

If the IDE can't open here, the tab explains what to change. It may ask you to
set an external URL, switch from **Password** to **AgentHive sign-in**, or
open AgentHive at its main address. If embedding isn't available, use
**Open in new tab**. See [External URLs](external-urls.md) for setup details.

The IDE has its own address and browser storage. Its page can't read the
AgentHive page or use the AgentHive session cookie directly. The **Reload**
control reloads the IDE; clipboard and full-screen access follow your browser's
permission settings.

## Status

At the top, **Status** shows the agent's Kubernetes namespace and its tags. An
agent with **AgentHive access** has its [key and child agents](#agenthive-access)
here, and an agent with the Kubernetes sandbox its **Sandbox permissions**.

Below that, it shows what's going on with the agent, refreshed every few
seconds:

- for a Degraded agent, a banner with the reason, a hint when it's a known
  workload problem, the last lines of a crash-looping container's log (from
  its previous run), or hostname conflict details when the cause is a host
  collision;
- for a failed create, which step failed, each repository's clone result
  with git's error and a hint for common problems; while AgentHive retries,
  the last failure and its hint remain visible. Use **Edit & retry** to
  correct the settings, or **Delete** to remove the agent;
- the latest change's steps, with how long each took. A task agent's
  **Pod starting** step shows each startup container's state and, when one has
  been running for more than five minutes, a warning with its elapsed time.
  Conditions include:
  **Applied** (the agent's settings are applied), **Ready** (its pod, or
  task, is up), and **HostConflict** (a hostname collides with another
  Ingress or HTTPRoute on the cluster);
- **Last unplanned restart** (persistent agents only): why and when the agent
  last restarted without anyone asking for it, for example because it ran out
  of memory or filled its home folder. The line is amber for the first hour.
  If the home folder's limit was the cause, a hint says where to
  [raise it](../reference/agent-options.md#storage-home-folder-size);
- **What a restart keeps** (persistent agents only): the folders that survive a
  restart, including your
  [Folders to keep](../reference/agent-options.md#folders-to-keep), and what is
  deleted;
- when there are hostname conflicts, a section that lists each conflict
  with the hostname, which field it's on, and the conflicting resource
  (kind, namespace, name, and AgentHive agent name if known);
- **Pods**: every pod in the agent's namespace, the build namespace (when
  buildkit is enabled), and capability namespaces, with each pod's namespace
  and workload label (buildkitd, etc.), its conditions, and each container's
  state, reason, restarts and image;
- **Volumes**: the agent's persistent volumes (Kubernetes PVCs) across all
  its namespaces, with their namespace, state and size;
- **Recent events** across all namespaces (agent, build, capability, and
  sandbox), newest first, with a **Warnings only** filter. Kubernetes keeps
  events for about an hour.

Credentials in URLs are removed from log lines and events. The values of
your credentials and environment variables are never shown.

![Status tab](../images/status.png)

For help with a status message or a common failure, see
[Troubleshooting](../reference/troubleshooting.md).

## Metrics

The **Metrics** tab appears when an administrator enables metrics. Choose 1 hour, 6 hours, 24 hours or 7 days. CPU and memory are shown separately for each component and container, with that container's requests and limits. Kubernetes sandbox workloads appear together in one **Sandbox** block: usage is summed across its pods, the header shows the namespace and current pod count, and the limit line uses the sandbox ResourceQuota. If the quota has no limits, requests are used; without a quota there is no limit line. The charts show the latest value (or the last value when collection is unavailable), the peak in the selected range, and request and limit lines. Peaks at 90% or more of a limit are highlighted as a warning. Hovering a chart shows the time and values; a crosshair follows the same time across all charts.

![Metrics for a persistent agent with a Kubernetes sandbox: a Sandbox block with two pods and its quota limits, and the agent pod's charts with a hatched gap where the agent was stopped](../images/agent-metrics.png)

A stopped agent has a labelled hatched gap rather than a line dropping to zero. Task agents keep history across runs and show a labelled band for each run. A finished task opens on seven days. Short-lived clone jobs may not be sampled. Before the first hour of data, the tab opens on one hour; there is no history from before metrics were enabled.

History is kept for seven days. Deleting an agent deletes its metrics during cleanup; renaming an agent keeps them. For longer history or alerting, use Prometheus.

## Network

![The Network tab: who can connect to the agent on the left, where it can connect on the right, with allowed, partly allowed and blocked lines](../images/agent-network-tab.png)

The **Network** tab shows who can connect to the agent and where it can
connect, under Open and Restricted egress. Select a line to see why the rules
allow or block it and how to change the rules. **Agent**, **Sandbox** and
**Build** switches appear for the namespaces the agent has. The diagram shows
what AgentHive's rules allow, not a connection test; blocked access depends on
the cluster's network plugin enforcing NetworkPolicies.

When the agent uses the [egress proxy](../admin/network.md#egress-proxy), the
diagram shows the proxy as a stop between the agent and the internet. Lines
that go through the proxy say "through the proxy"; presets that open the
internet directly appear as **Internet, around the proxy**. If the proxy isn't
running, the internet line shows as not reachable.

The **Egress proxy** section below the diagram lists what goes through the
proxy, what stays internal, and what connects directly by preset. It also
shows the complete **NO_PROXY** list with where each name comes from:
AgentHive, the agent itself, or a preset.

When the admin has set the proxy mode to **Required** and this agent hasn't
switched yet, a banner at the top explains that the agent keeps its current
access until it restarts. **Restart agent** applies the change.

Under Restricted egress or when the proxy mode isn't Off, **Edit access**
lets you change the proxy setting and egress presets. Changing the proxy
setting needs a restart: choose **Save and restart** or **Save, restart
later**. Changing only presets applies at once, without a restart.

The rules themselves are under **Show rules**. Each preset shows a
summary of its rules and where it comes from: required, default or chosen. If
applying the policies failed, those details show the error and "retrying":
AgentHive retries every minute.

Under Restricted egress, **Edit presets** lists the presets below the diagram.
Tick or clear one, and the diagram shows what would change. Nothing changes
until you click **Save**. The new rules apply within seconds, without a restart.

## The page header

The header is the same on every tab. Its buttons do what the matching actions
in the [Agents table](agents.md#row-actions) do, without leaving the page.

**Ask helper** is in the header on every tab. When there's little room, only
its question mark icon is shown. The panel opens beside the page so you can
read steps while keeping the terminal or IDE open. It answers about the agent
and the tab you have open, can explain which capability or network preset may
help, and says when a change takes effect. It only explains; it does not change
the agent. On an agent that failed to start, the same button also gets the
error and the optional recent log lines shown on **Status**; there is no second
button on that tab. See [Ask helper](ask-helper.md) for what is sent.

- **Edit** opens the [edit dialog](edit-agent.md#edit-mode). You can
  edit an agent if you own it, if you're an admin, or if sign-in is turned off.
  If a change needs a restart, you're asked to confirm it after you save.
- **Connections** lists the agent's web addresses, with **Open**, **Copy URL**
  and **Copy password** for password-protected addresses. AgentHive sign-in
  addresses say **Sign in with AgentHive** and have no password action. See
  [Connections panel](agents.md#connections-panel).
- **Restart agent** (opencode only) restarts opencode without replacing the
  pod, for example to apply a change to `opencode.json`. Your terminal tabs
  stay, and the web UI reconnects. A running task is cancelled; queued tasks
  stay queued. An agent created before this feature existed restarts its whole
  pod instead, until you update it once.
- **More actions** (⋯) has everything else.

![The More actions menu open in the agent page header](../images/agent-page-menu.png)

The **More actions** menu shows only what applies to this agent:

| Action | Good to know |
|---|---|
| **Start agent**, **Stop agent** | See [Stopping and starting agents](agents.md#stopping-and-starting-agents). |
| **Run task…** | Persistent agents only. Not available while the agent is stopped. |
| **Restart agent** | Shown when the agent has a web process. |
| **Back up…** | See [Back up an agent](#back-up-an-agent). |
| **Restore from backup…** | See [Restore from a backup](#restore-from-a-backup). |
| **Save config** | Saves the agent's setup for new agents. See [Saved configs](credentials.md#saved-configs). Not available while the agent is stopped. |
| **Save as template…** | See [Templates](templates.md#save-an-agent-as-a-template). |
| **Reset build cache** | Agents with Docker build only. Stops the build service and empties its cache. Builds that are running fail, but the agent and its terminal stay up. The **Status** tab suggests this when `buildkitd` keeps crashing. See [Storage](../reference/storage.md#buildkit-cache). |
| **Change owner** | Admins only. |
| **Delete** | Not available while deletion protection is on. |

**Tags** appear on the **Status** tab when the agent has any. Click one to
filter the Agents page by it; change them with **Edit**. See
[Tags](../reference/agent-options.md#tags).

![Tags on the Status tab, with the chips experimental and team:payments](../images/agent-page-tags.png)

**Other labels** you may see:

- **Started by webhook**: a [webhook](webhooks.md) created this task agent.
- **On hold**: a restored agent needs an administrator to resolve the restore
  issue first. Its tooltip gives the reason. You can only delete the agent
  until that's resolved.
- **Settings may be out of date**: a restored agent's settings may not match
  what it was running. Its tooltip gives the reason.
- **Not deployed**: a restored agent that isn't running yet, with empty
  volumes. **Start agent** deploys it and clones its repositories again; for a
  task agent, that runs the task again from the beginning. See
  [Not deployed agents](agents.md#not-deployed-agents).

### Open in new tab

**Open in new tab** opens the agent's own public URL for that view (its
hostname from the create dialog), when it has one. Sign in with the
username shown beside the link in the Agents table, and the password from
the matching **Copy … password** button there. See
[External URLs](external-urls.md).

## Back up an agent {#back-up-an-agent}

**Back up…** in the **More actions** menu downloads an encrypted copy of a
persistent agent, running or stopped, that you can edit. The agent is stopped
while the file downloads in your browser, and starts again when it's done.

You choose a passphrase. **Save it somewhere safe:** AgentHive doesn't keep it,
and the backup can't be opened without it.

The backup includes the volumes you select. If the agent has the code-server
IDE, its files can contain git logins, tokens and SSH keys, so protect both the
backup file and its passphrase.

## Restore from a backup

**Restore from backup…** in the **More actions** menu rolls an agent back to
a previous point from a backup file. Choose the file and its passphrase, then
review what changes: which volumes are replaced, whether the agent's settings
are restored from the backup, and which credentials need a replacement. The
agent restarts once after the upload is done. Its current volumes are deleted
only after it runs again.

The dialog is not available while the agent is backing up, already restoring,
or in the **Not deployed** phase. For a **Not deployed** agent, use **Start**
and choose **Fill the volumes from a backup file** instead.

## Create an agent from a backup file {#create-from-a-backup-file}

Open **New instance** on the Agents page and switch to **From backup file**.
Select the backup file and enter the passphrase used when it was made. Only the
start of the file is read for the preview, which shows the agent name, volumes,
credentials and capabilities that can be restored.

![New instance with the From backup file view selected](../images/new-instance-backup.png)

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

## AgentHive access

An agent with **AgentHive access** shows an **AgentHive access** panel on
the **Status** tab. The panel shows when its key was issued and last used,
the number of active children against its limit, and links to its children.
The **Children** badge in the header opens the child list and links back to
the panel. It turns amber at the limit. The limit is the agent's own
**maxChildren** if set, otherwise the fleet default (**Harness** page,
**defaultMaxChildren**, default 3). The server rejects further child
creation at the limit. **Rotate key** replaces the key and restarts the
parent workload. For a task-mode parent, that restart can run its task again
from the beginning. The key value is never shown in the UI. A child agent
does not get the panel.

![The AgentHive access panel: key issued and last used, Rotate key, two of three children active, and links to them](../images/access-agent-card.png)

![Rotate AgentHive access key? confirmation](../images/access-rotate-confirm.png)

## Pod Security badge and warnings

Kubernetes Pod Security levels limit what the containers in a namespace
may do: `restricted` is the strictest, `baseline` allows a little more,
and `privileged` allows anything. A shield badge next to the agent's name
shows the level of the agent's namespace: green for `restricted`, amber
for `baseline`, red for `privileged`. The tooltip says why. Agents
normally get `restricted`, including with the Browser capability. The
Docker build capability's BuildKit daemon runs in its own namespace
(`hive-<id>-build`), so it doesn't change the agent's level either.

![Agent page PSA badge](../images/agent-page-psa-badge.png)

When this agent's BuildKit daemon (buildkitd) actually runs privileged, a
red **Privileged BuildKit** badge appears in the header. Its tooltip says
that anyone controlling the agent's builds can gain root on the node. The
badge follows the mode the agent is running with, not the current fleet
setting: after the setting changes, it stays as it was until you run
**Update**. Agents created before the separate build namespace existed
count as privileged until updated. The create and edit dialog shows the
same red warning in its Docker build section when saving would apply the
privileged mode.

![Privileged BuildKit badge in the header with its tooltip](../images/agent-page-privileged-warning.png)
