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
[Create an agent](create-agent.md).

Task agents receive the environment variables configured for the agent,
including custom variables and attached environment credentials.
They also receive the agent's `AGENTHIVE_AGENT_NAME` and
`AGENTHIVE_AGENT_TYPE`; see the [environment variable reference](../reference/agent-environment.md)
for availability and other AgentHive-managed variables.

Task agents show a neutral **Task** badge with a checklist icon to the left
of the phase badge in the Agents table. Its tooltip shows the phase and,
for a finished task, when it finished (e.g. "Finished 5m ago"). The table
also shows a compact timing line under the phase. For a finished task, a
handoff badge appears next to the phase: it shows the outcome (e.g.
"completed") when the agent submitted a handoff, or "no handoff" / "invalid"
when it did not. In the sidebar, task agents use a checklist icon, with the
tooltip "*name* — one-shot task". In the Hive view they show a **TASK** pill
below the agent label; finished tasks are dimmed slightly, and hovering them
restores full opacity.

While the task pod is starting, the timing line shows `starting · init N/M ·
age`, where `N` is the number of completed init containers (startup
containers that run before the agent) and `M` is the total. Hover the line
to see the current container, or why it is waiting to start. If a running
init container takes more than five minutes, the line turns red and names
it with its elapsed time. Once the agent starts, the normal task timing line
appears.

**Quota.** Task agents count against the owner's per-user agent quota until
they finish (succeed or fail). If the owner is at the limit, creating a task
agent is rejected. Admins set the limits in **Settings → Users and access**.

### How a task agent differs

- **Instructions are required.** They're set at creation; when you
  [re-run](#re-run) the task, you can change them.
- **No editing.** A task agent can't be edited after creation. Re-run it
  with new instructions, or create a replacement to change other settings.
- **Runs on its own.** The agent works through the instructions without a
  terminal you can type into. The page may list a **TTY** tab while the
  task runs, but it can't connect. **Bash** gives you a shell while the
  task is running. Once the task succeeds or fails, nothing is running any
  more, so those tabs are disabled; **Output** and **Status** stay
  available.
- **No public URLs.** Task agents never get hostnames.
- **The browser is for the agent only.** With Browser or Browser
  (headless), the agent gets a Chromium browser it controls from code,
  through the Chrome DevTools Protocol at `http://127.0.0.1:9222`. You
  can't watch it: there's no browser desktop and no public URL. The page
  may list a Browser tab while the task runs, but there's nothing behind
  it. The browser stops when the task finishes. It needs Kubernetes 1.29 or
  later; on older clusters, creating the task fails with a version
  error.
- **What's kept.** The workspace, with your repositories and the files
   the agent wrote, is on a persistent volume by default. It's kept while
   the task agent exists, so you can [look at it](#finished-task-workspace)
   after the task finishes, and a re-run starts from it. The agent's config
   and data are temporary: they're gone once the task's pod is removed, at a
   time Kubernetes decides. A config restored from a
   [saved config](credentials.md#saved-configs) is the exception; it's kept
   like the workspace. [Storage](../reference/storage.md) has the details.
- **Temporary workspace.** When you choose **Temporary workspace** in the
   create dialog, the workspace is stored in a temporary directory on the
   node instead of a persistent volume. It's faster to start (no volume
   provisioning), uses no storage quota, and is deleted when the task ends.
   The downside is that you lose the workspace tab after the task finishes,
   can't use volume retention, and a re-run clones fresh rather than
   reusing the previous workspace. Webhook-triggered tasks use a temporary
   workspace by default unless the target template explicitly chooses
   **Keep workspace**. See [Storage](../reference/storage.md#temporary-workspace-for-tasks)
   for size limits and eviction behavior.

### Output tab

![Finished task Output tab with summary bar and Re-run button](../images/task-output.png)

**Output** streams the task's live log while it runs, from the pod, with a
**Follow** checkbox to keep it scrolled to the end. If the connection
drops, the stream reconnects and resumes where it left off, with no
duplicate or missing lines. Once the task finishes, the tab shows its full
captured output, without terminal color codes. **View output** in the Agents
table opens this tab.

For Claude Code, the log shows its response as it arrives, a short line for
each action it takes, and the first line of any error. It also includes the
start of the agent's reasoning, clipped to 300 characters per block, and
shows Claude's short description for a tool call when available. Reasoning
can repeat values the agent saw, so treat the live log as sensitive. Reasoning lines appear only when the model returns its reasoning as text; some models and settings return only an encrypted signature, and then the log has no reasoning lines. The log
leaves out tool results and shows the final answer at the end. Other agents
keep their existing log format. OpenCode task-mode output remains plain text.

The log fills the rest of the tab. The task's instructions appear above it,
collapsed to two lines; **Show more** expands long instructions to a
scrollable block of up to about a third of the tab, and the browser
remembers your choice. A summary bar above the log shows the task's local
start and finish times, duration, result and a handoff badge (outcome,
"no handoff", or "invalid"). Hover a time to see its time zone. The elapsed
counter pauses while the page is hidden.

Task agents also show a **Handoff** report when one is available, with the
reported outcome, any artifact links, and the agent's Markdown summary. Use
the run selector to read a previous run's report. A badge shows the submitted
outcome when available, or a state label: submitted, no handoff, invalid,
pending, or disabled.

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
the workspace volume is gone or unavailable, the page says so. For a task
that used a temporary workspace, the tab shows a note that the workspace
was deleted when the task ended.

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
Tasks inherit the agent's environment variables, including custom variables
and attached environment credentials.
Tasks started by a webhook are marked **Started by webhook** in the task list.

![Run task dialog with instructions, working directory, timeout and the option to continue until the agent hands off](../images/tasks-01-run-dialog.png)

The Run task dialog takes:

- **Instructions**, up to 64 KiB; the dialog shows how much you've used.
- **Repositories** to clone for the task, under **Add repositories…**.
  Repositories already attached to the agent are pre-checked.
- **Working directory**, by default `/workspace/tasks/<id>`.
- **Timeout**: 30 minutes, 60 minutes (the default), or 2 hours.
- **Continue until the agent hands off**, off by default, with **Maximum
  rounds**, 1 to 20. See [Run a task over several rounds](#several-rounds).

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

Messages started from Chat share this per-agent queue, so they wait for a
running task or another Chat run to finish. They use a separate Chat session
and do not appear in task history.

**Continue** appears for a succeeded or failed task when it captured a CLI
session and the agent definition supports continuation. It opens a dialog
with the original task and its first instruction line; enter the next
instructions to resume that session. Continued tasks show their parent task
in the history and details; select the parent link to return to its record.

![Tasks tab showing a running task, live log, queue, and cancelled task in history](../images/tasks-03b-queued-cancelled.png)

A running or queued task shows as a chip on the agent's table row and its
Hive hub, for example **TASK 3m · 1 queued**. The narrower Hive hub
shortens it to **TASK 3m +1** (or **+1 queued** if only queued work is
left); hover or focus the chip for the full status. Click the chip to open
the agent's Tasks tab. While a task runs, a **Task running** badge in the agent
page's header warns that typing in the TTY can interfere with it.

![Running task chip on the agents table](../images/tasks-04a-table-chip.png)

Actions that stop or replace the agent say which tasks they affect:

- **Stop** cancels the running task and all queued tasks.
- **Restart** and **Update with restart** cancel only the running task;
  queued tasks stay queued and run after the restart.
- **Delete** cancels all tasks, including queued ones.

![Stop confirmation showing task cancellation warning](../images/tasks-05a-stop-dialog.png)

![Finished task details and captured output](../images/tasks-06a-finished-output.png)

To run tasks from a script, see the [Tasks API guide](../api/guides/tasks.md).

Every task gives the agent a short handoff contract in its run-time
instructions. The agent is asked to write a final Markdown summary after its
work and validation; this does not change the instructions shown in task
history. The handoff is collected separately from the task output. On the
Tasks tab, select a task to read its report next to the output; each task in
the queue and history also shows a compact badge. Missing and invalid reports
include a state explanation, while task output and logs remain
available separately. See the [Tasks API guide](../api/guides/tasks.md) for
the handoff contract and API options.

**Finishing on handoff.** Both task agents and tasks on persistent agents
run a watcher alongside the agent's CLI. When the agent writes a valid
handoff file and then produces no output for 300 seconds, the watcher
terminates the CLI and all processes it started. The same applies when the
task's timeout is less than 30 seconds away. This means a task that has
finished its work and submitted a handoff will not remain Running while a
background job the agent started keeps the CLI alive. The task is recorded
as Succeeded with `endedBy: handoff`, distinguishing it from a normal CLI
exit. The contract text asks agents to stop their background jobs before
writing the handoff; the watcher is a safety net for when they don't.

![Persistent task details with its handoff report above the task output](../images/task-handoff.png)

An invalid report includes the reason the agent's file could not be shown.

![Task details showing an invalid handoff and the size-limit reason](../images/task-handoff-invalid.png)

A missing report says that the agent finished without writing one.

![Task details showing that the agent finished without writing a handoff](../images/task-handoff-missing.png)

Task agents retain the report for each run; use **Handoff run** to switch
between them.

![Task agent output with its two-run handoff selector](../images/task-mode-handoffs.png)

### Run a task over several rounds {#several-rounds}

An agent sometimes stops before the work is done. Turn on **Continue until
the agent hands off** in the Run task or Continue task dialog, and AgentHive
starts another round whenever a round ends without a handoff. All rounds
belong to the same task and continue the same session. Every round uses
tokens, and the timeout applies to each round, so a task can run for up to
**Maximum rounds** times the timeout.

The option needs an agent type that can continue a session. **Run again**
keeps the setting of the original task.

The Tasks tab shows, for example, **Round 2 of 10** while the task runs.
Afterwards it shows the number of rounds and why the task stopped:

| Text | Meaning |
|---|---|
| handed off | The agent wrote its handoff. |
| a round failed | A round ended with an error or ran into the timeout. |
| cancelled | Someone cancelled the task. |
| reached the maximum without a handoff | The last allowed round ended without a handoff. |
| stopped after 3 rounds without changes | Three rounds in a row changed nothing in the task's Git folder. |
| stopped: no session to continue | The agent didn't report a session that the next round could use. |

After the last three, the work may be unfinished. Read the output, then select
**Continue** to go on in the same session, if the button is there.

To use the option from a script, see the
[Tasks API guide](../api/guides/tasks.md).
