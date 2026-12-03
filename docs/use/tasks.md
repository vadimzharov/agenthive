# Tasks

A task is work you hand to an agent with written instructions, then come
back to for the result. There are two ways to run one:

- **A task agent**: a one-shot agent created in **Task** mode. It runs the
  instructions to completion and stops, and you can run it again later.
- **A task on a persistent agent**: queued on an agent you already have,
  running alongside its interactive session.

## Task agents

Create one with **New instance** and **Task** as the mode, and write the
**Task instructions**, for example `Run the test suite and summarize
failures.` The rest of the dialog works as for a persistent agent; see
[Create and edit an agent](create-edit-agent.md).

Task agents show a neutral **Task** badge with a checklist icon to the left
of the phase badge in the Agents table. Its tooltip shows the phase and,
for a finished task, when it finished (e.g. "Finished 5m ago"). The table
also shows a compact timing line under the phase. In the sidebar, task
agents use a checklist icon, with the tooltip "*name* — one-shot task". In
the Hive view they show a **TASK** pill below the agent label; finished
tasks are dimmed slightly, and hovering them restores full opacity.

### How a task agent differs

- **Instructions are required.** They're set at creation; when you
  [re-run](#re-run) the task, you can change them.
- **No editing.** A task agent can't be edited after creation. Re-run it
  with new instructions, or create a replacement to change other settings.
- **Runs non-interactively.** All agent types run the task without an agent
  TTY service. The page may list a **TTY** tab while the task runs, but it
  can't connect. **Bash** works while the pod is running. Once the task
  succeeds or fails, its pod tabs are disabled because no pod is running;
  **Status** stays available.
- **No public URLs.** Task agents never get hostnames.
- **Browser is CDP-only.** The Browser and Browser (headless) capabilities
  both run Chromium for the agent to drive over CDP at
  `http://127.0.0.1:9222` inside the pod. There's no browser desktop,
  Service, Ingress or public URL, and no hostname field in the dialog. The
  page may list a Browser tab while the task runs, but there's nothing
  behind it. The browser runs as a native Kubernetes sidecar (an init
  container with `restartPolicy: Always`) and stops when the task's main
  container finishes. It needs Kubernetes 1.29 or later; on older clusters
  the create is rejected with a version error.
- **Storage.** Config and data use `emptyDir` volumes (unless config is
  restored from a saved config, which uses a PVC). An `emptyDir` lasts as
  long as the pod: it's removed when Kubernetes deletes the task's pod,
  not when the Kubernetes Job reports completion, and AgentHive doesn't
  promise when that happens. The workspace is a PVC, kept for inspection and re-runs while
  the agent exists. See [Storage](../admin/storage.md).

### Output tab

![Finished task Output tab with summary bar and Re-run button](../images/task-output.png)

**Output** streams the task's live log while it runs, from the pod, with a
**Follow** checkbox to keep it scrolled to the end. If the connection
drops, the stream reconnects and resumes where it left off, with no
duplicate or missing lines. Once the task finishes, the tab shows its full
captured output, with ANSI codes stripped. **View output** in the Agents
table opens this tab.

The log fills the rest of the tab. The task's instructions appear above it,
collapsed to two lines; **Show more** expands long instructions to a
scrollable block of up to about a third of the tab, and the browser
remembers your choice. A summary above the log shows the task's local start
and finish times, duration and result; hover a time to see its time zone.
The elapsed counter pauses while the page is hidden.

### Re-run

For a finished task you may edit, a **Re-run** button appears in the page
header. It opens a dialog with the task's instructions filled in; edit them
or keep them. Submitting starts a new run in the same namespace: the old
output is cleared, the task goes back to Running, and the new output
appears when it finishes. The button is hidden while the task runs.

![Re-run dialog with instructions prefilled](../images/rerun-dialog.png)

### Finished task workspace

A finished task's page has a **Workspace** tab. Choose **Open workspace**
to start a temporary shell on the task's workspace volume, and **Close**
when you're done. The shell starts in `/workspace`. It closes after 30
minutes idle, and after eight hours at most. The tab lists the attached
credentials' names by kind (Env, SSH, Registry), never their values. If
the workspace volume is gone or unavailable, the page says so.

### Show finished tasks

When there are finished tasks (Succeeded or Failed), a **Show finished
tasks** toggle appears next to the Table/Hive switch. It's on by default.
Turn it off to hide finished tasks from the table and the Hive view;
persistent agents are never hidden. While it's off, it shows how many tasks
it hides, e.g. "Show finished tasks (3 hidden)". The setting isn't saved:
reloading the page shows all tasks again.

## Tasks on persistent agents {#tasks-on-persistent-agents}

Persistent agents have a **Tasks** tab for detached work that runs
alongside the interactive session. Submit work with **Run task…** in the
agent's table row, or **Run task** on the Tasks tab. The row action is
available only for persistent agents, and only while the agent is Running.

![Run task dialog with instructions, working directory and timeout](../images/tasks-01-run-dialog.png)

The Run task dialog takes:

- **Instructions**, up to 64 KiB counted in UTF-8 bytes; the dialog shows
  the byte count.
- **Repositories** to clone for the task, under **Add repositories…**.
  Repositories already attached to the agent are pre-checked.
- **Working directory**, by default `/workspace/tasks/<id>`.
- **Timeout**: 30 minutes, 60 minutes (the default), or 2 hours.

Errors appear in the dialog: a full queue (10 waiting tasks), a stopped
agent, or an agent that isn't Running.

The Tasks tab shows the running task, the queue (first in, first out) and
the history. Select a task to see its details. The running task shows a
live log, the elapsed time, and **Cancel**. Every queued task has a cancel
button too. History keeps the last 20 tasks, with status, exit code when
there is one, duration, and the reason when there is one. Select a finished
task to see its output, up to the last 64 KiB. **Run again** opens the
dialog filled in from a succeeded or failed task; only the first 2 KiB of
its instructions are kept, with a note when they were cut. **Purge**
removes a finished task and its saved output.

![Tasks tab showing a running task, live log, queue, and cancelled task in history](../images/tasks-03b-queued-cancelled.png)

A running or queued task shows as a chip on the agent's table row and its
Hive hub, for example **TASK 3m · 1 queued**. The narrower Hive hub
shortens it to **TASK 3m +1** (or **+1 queued** if only queued work is
left); hover or focus the chip for the full status. Click the chip to open
the agent's Tasks tab. While a task runs, a banner on the agent page warns
that typing in the TTY can interfere with it.

![Running task chip on the agents table](../images/tasks-04a-table-chip.png)

Actions that stop or replace the agent say which tasks they affect:

- **Stop** cancels the running task and all queued tasks.
- **Restart** and **Update with restart** cancel only the running task;
  queued tasks stay queued and run after the restart.
- **Delete** cancels all tasks, including queued ones.

![Stop confirmation showing task cancellation warning](../images/tasks-05a-stop-dialog.png)

![Finished task details and captured output](../images/tasks-06a-finished-output.png)

To run tasks from a script, see the [Tasks API guide](../api/guides/tasks.md).
