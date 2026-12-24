# Your first task

A **task** is work you hand to an agent and come back to later: you write
the instructions, the agent works through them on its own, and you read the
result. There are two kinds:

- a **task agent** runs once, in a fresh environment of its own, and stops
  when it's done;
- a **task on a persistent agent** runs alongside that agent's interactive
  session, in the same workspace.

This page tries both with the repository, SSH key and gateway key from
[Your first agent](first-agent.md).

## 1. Run a task agent

On **Agents**, click **New instance**. In step 1, name it `hello-task` and
choose **Task** as the **Mode**. A **Task instructions** box appears. Write
what the agent should do, as you would ask it in its terminal:

```text
The repository is cloned in /workspace. List its top-level folders and
say in one sentence what each one is for.
```

Name the folder in the instructions: an opencode task agent doesn't start
in `/workspace`, so "this repository" alone may not find it. Set up the **LLM gateway** the same way as
for `hello-agent` (pick `team-gateway`, switch to **Custom**, tick **Make
this the default model**), then do steps 2 and 5 as before: the same
repository, `github-deploy-key` and `llm-gateway-key`. Click **Create**.

The new row on **Agents** has a **Task** badge. It goes from
**Provisioning** to **Running** and ends at **Succeeded** (or **Failed**).

## 2. Read the result

Click `hello-task`. Its page opens on **Output**: the live log while the
task runs, and the full output once it's done, with when it started and
finished and how long it took. Your instructions are at the top.

![A finished task's Output tab](../images/gs-task-output.png)

## 3. Run it again

Click **Re-run** in the page header to run the task again in the same
workspace, with the same or edited instructions. The old output is
cleared, and the new output appears as the task runs.

![The Re-run dialog with the instructions filled in](../images/gs-task-rerun.png)

A finished task agent keeps its workspace until you delete it, so you can
re-run it or look at the files it left. Delete it from its row on
**Agents** when you no longer need it.

## 4. Queue a task on a persistent agent

For work on an agent you already use, there's no need for a new one.
Open `hello-agent`, go to the **Tasks** tab and click **Run task**. Write
the instructions:

```text
Count the Go test files under /workspace/internal and report the number
per package, as a short table.
```

![The Run task dialog on hello-agent](../images/gs-ptask-dialog.png)

Click **Start task**. The task runs next to the interactive session, so you
can keep using the **TTY** meanwhile. The **Tasks** tab shows the running
task with its live log, the queue (tasks run one at a time, in order) and
the history. Select a finished task to read its output.

![A finished task in hello-agent's Tasks tab](../images/gs-ptask-done.png)

## Next

- An agent can also hand work to task agents of its own: start them with
  their own instructions and credentials, follow their progress and collect
  their results. See how AgentHive itself is built that way in
  [What you can do with it](../index.md#what-its-for).
- [Tasks](../use/tasks.md) covers timeouts, working directories, queues,
  cancelling and the finished-task workspace.
- [Work with an agent](../use/agent-page.md) covers the agent page's tabs.
- [Use AgentHive](../use/index.md) explains everything you can set up for
  your agents, and where it is in the UI.
- When you're done trying things out, delete `hello-agent` and `hello-task`
  from **Agents**. Deleting an agent removes its namespace and its
  workspace.
