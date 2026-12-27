# Permanent workers

In [An orchestrator that delegates issues](orchestrator.md), each worker does
one job and is deleted. An orchestrator can also create **persistent** child
agents that stay running and accept many tasks. This is useful when a worker
needs to remember earlier work, or when setting one up takes long.

This page has two examples: a [pair of workers](#create-the-permanent-workers),
where one writes code and the other reviews it, and
[one ongoing conversation](#one-ongoing-conversation) with a single worker.

Set up an SSH key, a GitHub token and signed-in saved configs first, as in
[Before you start](orchestrator.md#before-you-start).

## Create the permanent workers

Create a persistent orchestrator (Claude Code or opencode) with the AgentHive
access capability, then give it this first task:

```text
Use your AgentHive access skill to create two persistent child agents.
They are long-lived workers: never delete or recreate them unless I ask.

- dev-worker: Codex. Implements changes and opens pull requests.
- review-worker: Claude Code. Reviews pull requests, never pushes code.

For both:
- Attach the repository git@github.com:ORG/REPO.git and an SSH key that can
  access it.
- Use a saved config for that agent type, so it is already signed in.
- Attach the GitHub token. Give them the toolbox and terminal capabilities.

After creating both agents, use their returned IDs to run
`ah wait --running <dev-worker-id> <review-worker-id>` before sending their
test tasks.

Then give each a small test task: report the current branch and the last
commit. Tell me the results and which credentials you attached.
```

## Give them work

Once the workers are running, create a new task on the orchestrator:

```text
Use your existing workers. Find them by name in your list of children.
Do not create new ones and do not delete them when you finish.

Goal: implement issue #123 in ORG/REPO.

1. Give dev-worker a task to implement it and open a PR. Run the task in the
   repository folder (set workdir to the cloned repository path), on a new
   branch from an up-to-date main. Ask for a handoff with the PR link, test
   results and anything unfinished.
2. When it finishes, give review-worker a task to review that PR.
3. If the review finds problems, send them to dev-worker as a continuation of
   its previous task (use continueTask with the previous task ID). Stop after
   3 rounds.

Workers can't ask questions: tell them to decide and report what they decided.
Never merge. At the end, give me the PR link and a short summary.
```

## Things to know about permanent workers

- **Workers are kept only if the prompt says so.** The built-in AgentHive
  access skill tells the agent to delete persistent children when it is
  done. Override this by telling it explicitly to keep them.
- **Without `workdir`, a task starts in its own directory.** Each task on a
  persistent worker runs in `/workspace/tasks/<task-id>` by default, not in
  the repository. Set `workdir` to the repository path so the worker can
  find the code.
- **`continueTask` is needed for context.** When a worker must remember the
  previous task's conversation, pass `continueTask` with the prior task ID.
  Without it, the new task starts fresh.
- **Persistent workers count toward the child limit.** Even when idle, they
  count against **Max concurrent children**. One task runs at a time per
  worker; up to 10 tasks can wait in the queue.
- **Deleting the parent deletes its workers.** An agent can only give tasks
  to agents it created.
- **Long tasks can continue across rounds.** When the worker stops without
  handing off, `autoContinue` starts another round in the same task. Use it
  when a task may need several passes, not as an unlimited retry: the limit
  is 1 to 20 rounds including the first, and every round uses tokens. A task
  chain can run for up to `maxRounds` times its per-round timeout. It only
  continues after a missing handoff; a submitted or invalid handoff, failure,
  cancellation, reaching the round limit, three rounds in a row with no
  Git-visible changes, or a missing session ends it. The task needs handoff
  enabled and an agent definition with task sessions. For example, include
  these fields in a task request body:

  ```json
  {
    "instructions": "Implement the change and verify it.",
    "handoff": {"request": "Report the result and anything unfinished."},
    "autoContinue": {"maxRounds": 5}
  }
  ```

  The request shape follows the [task API guide](../api/guides/tasks.md#tasks-submitted-to-a-persistent-agent).

## One ongoing conversation with a worker {#one-ongoing-conversation}

Use one persistent child when you want each of your requests to build on the
same conversation. Create it with the AgentHive access capability and give
the parent this task:

```text
Use your AgentHive access skill.

Create one persistent child agent named "builder" (Claude Code, mode
persistent, no taskInstructions) with the repository git@github.com:ORG/REPO.git,
cloned into its own folder (cloneIntoSubdir: true, so it lands in
/workspace/REPO), and the SSH key KEY-NAME. Keep it: don't delete it when
you finish.

After creating the builder, run `ah wait --running <builder-id>` with its
returned ID before creating the first task.

Run all my requests to builder as ONE conversation:
- The first request is a normal task with workdir /workspace/REPO.
- Every later request must set "continueTask" to builder's most recent
  finished task ID (find it with GET /api/instances/<builder id>/tasks;
  take the newest one with "continuable": true) and the same workdir.
- Never start a new conversation with builder unless I say "fresh start".

Ask for a handoff on every task and give me its summary.

First request: <...>
```

Send later requests in either of these ways:

- **Continue the parent's own task** on its Tasks tab with "Next request for
  builder: ...". The parent still has builder's ID and previous task ID.
- **Start a new task on the parent** and repeat the rule to continue builder's
  newest continuable task. The parent can find it in the child's task list.

With one repository, AgentHive clones it directly into `/workspace`. The
repository is in `/workspace/<repo-name>` only with two or more repositories
or when the create request sets `cloneIntoSubdir: true`; otherwise the
example's `/workspace/REPO` workdir would not exist.

## See also

- [AgentHive access](../use/capabilities/agenthive-access.md): child limits,
  deletion and which credentials a child can get
- [Delegating to child agents](../api/guides/delegating-to-child-agents.md):
  the API workflow
