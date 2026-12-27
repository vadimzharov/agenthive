# Tasks

For task-mode templates and deploying tasks from templates, see the
[agent templates guide](templates.md).

AgentHive has two different task workflows. A **task-mode instance** is a
one-shot agent run whose instance can be rerun. A **persistent-agent task** is
a queued request submitted to an already-running persistent instance. The
routes, records, storage, and cleanup differ; choose the workflow first.

This guide uses the authenticated-client setup and shell conventions from
[Working with agents](working-with-agents.md). In `local`, `oidc` or `proxy`
auth mode, use a `full` API key for every write and sensitive route, including log
endpoints and persistent-task output. A `read-only` key can inspect instance
state and persistent-task metadata, but cannot mutate. The ordinary task-mode
instance GET includes captured `taskOutput`, so read-only keys can see that
field even though they cannot call the sensitive logs route. An owner can
operate on their own instance; admins can operate on any instance. Use only an
instance ID returned by your own create response. Output and logs can contain source,
credentials accidentally printed by an agent, or other sensitive data; keep
them out of terminal transcripts, CI logs, and shared artifacts. Never enable
shell tracing around a bearer token.

The examples below use synthetic values, POSIX shell, `curl`, and `jq`. They
store response bodies in temporary files, check transport and HTTP failures,
and bound polling. Set `AH` and `AH_TOKEN` as described in the linked setup.

An instance key issued to an **AgentHive access** orchestrator can create
task-mode children and follow their task state and output. The child is
linked to the orchestrator automatically. The key cannot add the capability
to a child, so child agents cannot create grandchildren. A child's output
and logs are still sensitive data; keep them out of shared logs and
transcripts. See [Instance-scoped API keys](conventions.md#instance-scoped-api-keys).

## Task-mode instances

Create an instance with `mode: "task"` and non-empty `taskInstructions`.
Task-mode and persistent-agent tasks receive the instance's configured
environment variables, including custom `env` values and environment
credentials.
`POST /api/instances/check` accepts the same JSON body and returns `200` on a
valid preflight; it does not create anything. `POST /api/instances` returns
`202` and an instance object while provisioning, or `201` with `?wait=true`
when the controller has applied the request. Invalid values return `400`; a
name conflict returns `409`. A successful create does not
mean the run is finished. The agent type and capabilities must support task
mode; use the caller-visible capability catalog and satisfy capability
prerequisites, including any agent authentication and capability settings
your run needs (for example, repository cloning needs toolbox plus an
attached SSH credential). `taskInstructions` is the agent's natural-language
task prompt; it is not a shell command. The example below assumes you have
created an env credential accessible to the caller, with a key named
`LLM_API_KEY`, and know its stable ID, gateway base URL, and model ID. Replace
the synthetic placeholders before running it. The OpenCode gateway maps that
credential to the generated provider. Alternatively, restore an OpenCode saved
config with provider configuration using `restoreConfigFromId`; saved configs
contain config files only and do not include login or session state. Attach the
provider's required environment credential (for example, `LLM_API_KEY` for the
generated gateway provider), or use another supported noninteractive
authentication method for the task. See the [create fields](../index.md)
for all options.

```sh
ENV_CREDENTIAL_ID='<caller-accessible-env-credential-id>'
GATEWAY_URL='https://gateway.example.invalid/v1'
MODEL_ID='example-model'
body=$(jq -n --arg credential "$ENV_CREDENTIAL_ID" --arg gateway "$GATEWAY_URL" --arg model "$MODEL_ID" '{name:"task-example-001",agentType:"opencode",mode:"task",taskInstructions:"Summarize the files available in the workspace",envCredentialIds:[$credential],llmBaseUrl:$gateway,llmModels:[$model],llmSetDefault:true}')
tmp=$(mktemp)
trap 'rm -f "$tmp"' 0 HUP INT TERM
code=$(curl -sS -o "$tmp" -w '%{http_code}' -X POST "$AH/api/instances/check" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'Content-Type: application/json' \
  -d "$body") || exit 1
if [ "$code" != 200 ]; then printf 'preflight failed: HTTP %s\n' "$code" >&2; exit 1; fi
code=$(curl -sS -o "$tmp" -w '%{http_code}' -X POST "$AH/api/instances?wait=true" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'Content-Type: application/json' \
  -d "$body") || exit 1
if [ "$code" != 201 ]; then printf 'create failed: HTTP %s\n' "$code" >&2; exit 1; fi
INSTANCE_ID=$(jq -er '.spec.id | strings | select(length > 0)' "$tmp") || exit 1
printf 'Created your task-mode instance: %s\n' "$INSTANCE_ID"
```

Read `GET /api/instances/{id}` for `phase`, `taskStatus`, `taskOutput`,
`taskStartedAt`, and `taskCompletedAt`. Phases for this mode are `Running`,
`Succeeded`, and `Failed`. The timestamps are RFC3339 UTC and may be absent
when an older task did not start; completion time can fall back to Job
completion or controller observation. Captured output is limited to the last
64 KiB. The ordinary instance GET is allowed to read-only keys and includes
the captured `taskOutput` field, so treat even that response as sensitive.
`GET /api/instances/{id}/logs` returns a plain-text log snapshot from the task
pod (and is distinct from the captured `taskOutput` field on the instance);
`?follow=true` streams Server-Sent Events. `?tailLines=N` (default 1000,
maximum 10000) limits the snapshot to the last N lines. Both are sensitive
reads. Check HTTP status before inspecting a response; a missing/inaccessible
instance is reported as `404`.

For Claude Code task-mode agents, the log projects assistant text as it
arrives, one short line per tool call, and the first line of tool errors. It
omits thinking and tool results and places the final answer last. Other agent
types keep their existing CLI output; OpenCode task-mode output remains plain
text.

Add `?wait=55` to wait for a task-mode run to finish; persistent instances
return immediately from this instance route. Task record reads also accept
`?wait=55` and wait for that task to reach `Succeeded`, `Failed`, or
`Cancelled`. On timeout both reads return the current body with HTTP 200. The
maximum is 300 seconds. Clients behind an ingress or Gateway should use
`wait` no greater than 55 seconds, or raise the proxy read timeout. At most
five waits may be active per API key or session user; an excess request gets
HTTP 429.

```sh
tmp=$(mktemp)
trap 'rm -f "$tmp"' 0 HUP INT TERM
attempt=0
while [ "$attempt" -lt 300 ]; do
  attempt=$((attempt + 1))
  code=$(curl -sS -o "$tmp" -w '%{http_code}' "$AH/api/instances/$INSTANCE_ID" \
    -H "Authorization: Bearer $AH_TOKEN") || exit 1
  if [ "$code" != 200 ]; then printf 'status read failed: HTTP %s\n' "$code" >&2; exit 1; fi
  phase=$(jq -r '.phase // ""' "$tmp")
  case "$phase" in
    Succeeded|Failed)
      jq '{phase,taskStatus,taskStartedAt,taskCompletedAt,message}' "$tmp"
      umask 077
      output_file=$(mktemp)
      jq -r '.taskOutput // ""' "$tmp" > "$output_file"
      printf 'Captured output saved to %s; remove it after review.\n' "$output_file"
      break
      ;;
  esac
  sleep 2
done
case "$phase" in Succeeded|Failed) ;; *) printf 'timed out waiting for task after 10 minutes\n' >&2; exit 1 ;; esac
```

To rerun a finished task-mode instance, `POST /api/instances/{id}/rerun`
accepts an optional JSON object. Omit `taskInstructions` to reuse the
previous prompt or provide a new one; an empty body is treated as `{}`. It
returns `202` with the instance;
poll status again until the new run reaches a terminal phase. It returns
`400` for an invalid body or non-task instance, `404` for an absent/deleting
instance, and `409` while provisioning or running, while a workspace helper
is open, or while another change is in progress.
Task-mode instances cannot be edited, restarted, stopped, or started.
Each run gets fresh config and data `emptyDir` volumes, which are discarded
when that run's pod is deleted. If creation used `restoreConfigFromId`, the
restored config is instead held on a config PVC and reused by later runs; the
snapshot is restored only once. The workspace is a PVC and its files remain
available across reruns. Review or clean up prior run files before rerunning
if they could affect the new task. The old Job is deleted, and AgentHive
retries rerun reconciliation while its old Job or pods still exist; the new
run begins after they are gone.

```sh
tmp=$(mktemp)
trap 'rm -f "$tmp"' 0 HUP INT TERM
code=$(curl -sS -o "$tmp" -w '%{http_code}' -X POST \
  "$AH/api/instances/$INSTANCE_ID/rerun" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'Content-Type: application/json' \
  -d '{"taskInstructions":"Summarize the supplied workspace again"}') || exit 1
if [ "$code" != 202 ]; then printf 'rerun failed: HTTP %s\n' "$code" >&2; exit 1; fi
jq '{spec:{id:.spec.id},phase,taskRun,requestId}' "$tmp"
```

### Task workspace lifecycle

A finished task can expose a temporary helper shell only when its workspace
volume exists. `GET /api/instances/{id}/workspace` reports status;
`POST /api/instances/{id}/workspace` opens or returns the helper status and
returns `200`; `DELETE` closes it and returns `200` with `{"status":"closed"}`.
Unavailable workspaces return `409`. The shell itself is the
`GET .../workspace/shell` WebSocket endpoint, not a normal HTTP response;
the upgrade returns `409` when unavailable or `503` if the helper pod is not
running.
Close the helper before rerunning. It has a 30-minute idle timeout and an
8-hour maximum lifetime; instance deletion also removes the instance
workspace. Open the helper by POSTing the endpoint with no body, then
connect to the shell through the WebSocket:

```sh
tmp=$(mktemp)
trap 'rm -f "$tmp"' 0 HUP INT TERM
code=$(curl -sS -o "$tmp" -w '%{http_code}' -X POST \
  "$AH/api/instances/$INSTANCE_ID/workspace" \
  -H "Authorization: Bearer $AH_TOKEN") || exit 1
if [ "$code" != 200 ]; then printf 'workspace open failed: HTTP %s\n' "$code" >&2; exit 1; fi
jq '{status,podReady,idleDeadline}' "$tmp"
```

After using the shell, check status and close the helper explicitly:

```sh
tmp=$(mktemp)
trap 'rm -f "$tmp"' 0 HUP INT TERM
for method in GET DELETE; do
  code=$(curl -sS -o "$tmp" -w '%{http_code}' -X "$method" \
    "$AH/api/instances/$INSTANCE_ID/workspace" \
    -H "Authorization: Bearer $AH_TOKEN") || exit 1
  if [ "$code" != 200 ]; then printf 'workspace %s failed: HTTP %s\n' "$method" "$code" >&2; exit 1; fi
  jq . "$tmp"
done
```

When you no longer need the task-mode instance, delete only the instance you
created with `DELETE /api/instances/{id}?confirm=true`. Deletion is
asynchronous (`202`) unless `?wait=true` is supplied, in which case success
returns `204`. Instance deletion removes its namespace and PVC objects; whether
the backing PV data is also removed depends on the PV reclaim policy and
`volumeRetentionPolicy` (which can retain PVs). This example waits for
deletion:

```sh
tmp=$(mktemp)
trap 'rm -f "$tmp"' 0 HUP INT TERM
code=$(curl -sS -o "$tmp" -w '%{http_code}' -X DELETE \
  "$AH/api/instances/$INSTANCE_ID?confirm=true&wait=true" \
  -H "Authorization: Bearer $AH_TOKEN") || exit 1
if [ "$code" != 204 ]; then printf 'delete failed: HTTP %s\n' "$code" >&2; exit 1; fi
```
Task-mode instances do not provide the persistent-agent task queue described
next.

## Tasks submitted to a persistent agent

These tasks run on an existing `persistent` instance in `Running` phase. It
must also have working provider authentication; `Running` reports lifecycle
state and does not prove the agent can authenticate to a model provider. An
OpenCode saved config provides provider configuration only, so its required
credential or another supported noninteractive authentication method must
already be available on the instance. They do not create another instance.
`POST /api/instances/{id}/tasks` requires one
JSON object with `instructions` (1 byte to 64 KiB). Optional `repos` entries
need toolbox and an attached SSH credential; optional `workdir` must resolve
under `/workspace` (default `/workspace/tasks/<task-id>`); `timeoutSeconds`
defaults to 3600 and ranges from 1 to 86400. Unknown fields are rejected.
A later request can include `continueTask` with the ID of a completed task on
the same instance. The parent must have a captured CLI session (`sessionId`);
otherwise the request returns `409`. Unknown or cross-instance task IDs return
`404`. The continuation inherits the parent's workdir unless you supply
`workdir`, and records `continuedFrom` for lineage. Every task in a
continuation chain shares one CLI session: continuing any task resumes the
whole conversation, including later rounds, rather than branching from that
task. Continue the newest continuable task to keep the chain easy to follow.
Older records have no
session ID and cannot be continued. Continuation is available only when the
agent definition has a task session configuration; `GET /api/agent-definitions`
reports this as `canContinue`. A request to continue on a definition without
session support returns `409`. Avoid using the same session in the
interactive terminal while a continuation task is running.
The create call returns `202` and a task record with its task ID. Invalid
requests return `400`, missing or inaccessible instances return `404`, and
an instance that is not running or a full queue returns `409`. At most 10
tasks may wait in FIFO order and one may run.

Agents with an updated AgentHive access CLI report a run end with
`ah run ended <task-id>` after writing its exit code. The report is a hint:
AgentHive checks the active run in the agent pod before updating its record.
Only the agent's instance key can report, and a non-active or other agent's
run returns `404`. `ah run ended --check` tests locally whether the installed
CLI has this command and the agent has its URL and key; it makes no API call.
Until an existing agent is updated, AgentHive continues checking it every
five seconds.

`GET /api/instances/{id}/tasks` returns up to 20 newest records. A record has
`id`, `status`, `createdAt`, `requestedBy`, and a short `preview`, and may
include `startedAt`, `completedAt`, `exitCode`, `reason`, `sessionId`,
`continuable`, and `continuedFrom`. `continuable` is `true` when the task
captured a CLI session, so it can be continued. Status is
`Queued`, `Running`, `Succeeded`, `Failed`, or `Cancelled`. A read-only key
can list and inspect these records, but cannot submit, cancel, or access
output/logs. The following example saves the task ID from your own accepted
response and polls its record for at most 20 minutes:

```sh
tmp=$(mktemp)
trap 'rm -f "$tmp"' 0 HUP INT TERM
code=$(curl -sS -o "$tmp" -w '%{http_code}' -X POST "$AH/api/instances/$INSTANCE_ID/tasks" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'Content-Type: application/json' \
  -d '{"instructions":"Summarize the repository without changing files","timeoutSeconds":900}') || exit 1
if [ "$code" != 202 ]; then printf 'task submission failed: HTTP %s\n' "$code" >&2; exit 1; fi
TASK_ID=$(jq -er '.id | strings | select(length > 0)' "$tmp") || exit 1
attempt=0
while [ "$attempt" -lt 600 ]; do
  attempt=$((attempt + 1))
  code=$(curl -sS -o "$tmp" -w '%{http_code}' \
    "$AH/api/instances/$INSTANCE_ID/tasks/$TASK_ID" \
    -H "Authorization: Bearer $AH_TOKEN") || exit 1
  if [ "$code" != 200 ]; then printf 'task status failed: HTTP %s\n' "$code" >&2; exit 1; fi
  task_status=$(jq -r '.status' "$tmp")
  case "$task_status" in
    Succeeded|Failed|Cancelled) jq '{id,status,createdAt,startedAt,completedAt,exitCode,reason,preview}' "$tmp"; break ;;
  esac
  sleep 2
done
case "$task_status" in Succeeded|Failed|Cancelled) ;; *) printf 'timed out waiting for task record after 20 minutes\n' >&2; exit 1 ;; esac
```

Continue the completed task's session by passing its ID as `continueTask`.
The workdir is inherited by default; supply `workdir` to override it.

```sh
code=$(curl -sS -o "$tmp" -w '%{http_code}' -X POST \
  "$AH/api/instances/$INSTANCE_ID/tasks" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'Content-Type: application/json' \
  -d "$(jq -n --arg parent "$TASK_ID" '{instructions:"Continue with the earlier task context",continueTask:$parent}')") || exit 1
if [ "$code" != 202 ]; then printf 'continuation failed: HTTP %s\n' "$code" >&2; exit 1; fi
jq '{id,continuedFrom,sessionId,workdir}' "$tmp"
```

For longer tasks, add `autoContinue` to the task request to let the runner
start another round in the same task when a round ends without writing a
handoff:

```json
{
  "instructions": "Implement the change and verify it.",
  "handoff": {"request": "Report the result and anything unfinished."},
  "autoContinue": {"maxRounds": 10}
}
```

`maxRounds` is required and includes the first round; its allowed range is 1
to 20. Every round uses tokens, and the chain can take up to `maxRounds` times
`timeoutSeconds` because the timeout applies separately to each round. The
option requires handoff to be enabled and an agent definition with
`task.session`; invalid combinations return `400`. It can be combined with
`continueTask`, in which case the first round resumes that task's session.
Without `autoContinue`, tasks keep the existing single-round behavior.

Only a missing handoff starts another round. A submitted or invalid handoff,
a failed or cancelled round, the round limit, three consecutive rounds with
no Git-visible changes, or a missing session ID ends the chain. A task in a
Git working folder checks its commit, diff, and untracked non-ignored files;
the task's `.agenthive` directory is excluded. When Git is unavailable or the
folder is not a repository, the round limit is the only progress limit.
`autoContinue` stays on one task record and one task ID. That record includes
`autoContinue.maxRounds`, the current `round`, and the terminal `stopReason`
(`handoff`, `failed`, `cancelled`, `max-rounds`, `no-changes`, or `no-session`).
For example, a task that reaches the round limit can be `Succeeded` with a
missing handoff and `stopReason: "max-rounds"`.

After it finishes, `GET /api/instances/{id}/tasks/{taskId}/output` returns
plain text capped at the last 64 KiB (`409` while queued/running, `404` if
missing). `GET .../logs` returns a bounded snapshot, including the current
tail while running; add `?follow=true` to stream only while `Running`.
`?tailLines=N` (1–10000) returns only the last N lines of the snapshot; it
cannot be combined with `follow=true` (400). Invalid values (non-integer, 0,
or negative) also return 400. A follow stream sends the rest of the log and
ends when the task finishes, so a client can treat the end of the stream as
the end of the task's output.

For Claude Code tasks on a persistent agent, the live log shows assistant
text as it arrives, one short line per tool call, and the first line of tool
errors. Each non-empty thinking block appears as `Thinking:` followed by its
start, clipped to 300 characters after whitespace is collapsed. Tool calls
use Claude's description when available and otherwise show the clipped
command (Edit, Read, and Write show their file path). Redacted thinking, thinking blocks
that carry only a signature, and tool results are omitted, and the final answer appears last. The reasoning
lines can repeat values the agent saw, so treat task logs and output as
sensitive. OpenCode persistent-agent tasks keep their existing text
projection, while Codex and pi keep their CLI output. In task mode, OpenCode
output remains plain text and other agent types keep their existing CLI
output.

Unknown tasks or instances return `404`; live follow returns `409` unless the
task is `Running`. Both endpoints are sensitive and require a full-scope key. The durable record
and captured tail are held in AgentHive-owned ConfigMaps; runner logs also
exist on the agent workspace. History is bounded to 20 records and older
output may be rotated away. Purge a terminal task and its output with
`DELETE /api/instances/{id}/tasks/{taskId}` (`204`). For queued/running work,
the same DELETE requests cancellation and returns `202`; poll its record
until terminal before purging it. Cancellation terminates the process group
for a running task. If you need output from a terminal task, retrieve it
before a DELETE that returns `204`, because that response purges the record
and output. A task or instance that is missing returns `404`.

```sh
tmp=$(mktemp)
trap 'rm -f "$tmp"' 0 HUP INT TERM
code=$(curl -sS -o "$tmp" -w '%{http_code}' \
  "$AH/api/instances/$INSTANCE_ID/tasks/$TASK_ID/output" \
  -H "Authorization: Bearer $AH_TOKEN") || exit 1
if [ "$code" != 200 ]; then printf 'sensitive output read failed: HTTP %s\n' "$code" >&2; exit 1; fi
# Keep output in a protected local file; do not print it into shared logs.
umask 077
output_file=$(mktemp)
cp "$tmp" "$output_file"
printf 'Output saved to %s; remove it after review.\n' "$output_file"
```

To request cancellation before a task finishes, use its task ID. A queued or
running task returns `202`; a task that is already terminal is purged and
returns `204` instead. If it is terminal and you need its output, retrieve
that output first. Check that the response is one of those statuses:

```sh
tmp=$(mktemp)
trap 'rm -f "$tmp"' 0 HUP INT TERM
code=$(curl -sS -o "$tmp" -w '%{http_code}' -X DELETE \
  "$AH/api/instances/$INSTANCE_ID/tasks/$TASK_ID" \
  -H "Authorization: Bearer $AH_TOKEN") || exit 1
case "$code" in
  202) printf 'Cancellation accepted; poll the task record until terminal.\n' ;;
  204) printf 'Task was terminal; its record and output were purged.\n' ;;
  *) printf 'task cancel/purge failed: HTTP %s\n' "$code" >&2; exit 1 ;;
esac
```

Restart, update with restart, stop, or delete of the persistent instance
cancels active tasks; restart and update preserve queued requests, while stop
and delete cancel them too. Editing without a restart does not cancel tasks.
Deleting the instance removes its task records and storage. For complete
request/response and persistence details, see [persistent-agent tasks in the
REST API reference](../index.md).

## Readiness timeout

Before the agent CLI starts, a task instance waits for its buildkitd and
registry workloads (when those capabilities are on). The wait is bounded by
the instance chart value `task.readiness.timeoutSeconds` (default 300). If a
workload isn't ready in time, the task exits with code 42 (buildkitd) or 43
(registry), `taskStatus` becomes `Failed`, and `message` names the workload,
for example `timed out waiting for buildkitd after 300s`. Check the
instance's details for the workload's own failure, such as an image pull
error.

## Ask the documentation helper

When an administrator has selected a helper agent, a signed-in browser
session can ask about the current page through `GET /api/helper` and
`POST /api/helper/questions`. The helper must be a persistent built-in agent
with the AgentHive docs capability and without AgentHive access or the
Kubernetes sandbox. API keys and agent tokens cannot use these routes.

The ask body contains `place`, a built-in `docsPage` path (optionally with an
anchor), a `question`, and up to 16 labelled `fields`. `place` uses lowercase
letters, digits, hyphens, and slashes (for example, `images/recipe-editor`).
Each field value can be up to 8 KiB; all field labels and values together are
limited to 8 KiB. Labels that name credentials or secret fields are refused. The
server reads the requested page from its own built-in docs site and adds up to
10,000 characters, plus other page titles and paths, to the task prompt. The
server treats page context and documentation as data. It does not read
credential values into the prompt.

```json
{
  "place": "agent-page",
  "docsPage": "/docs/use/agent-page/#status",
  "fields": [{"label": "Agent status", "value": "Running"}],
  "question": "How can I see this task's output?"
}
```

The accepted response contains an opaque question `id` and task `status`.
Poll `GET /api/helper/questions/{id}` to read answer text so far; add
`?wait=55` to wait for an update. Use `DELETE` on the same route to cancel a
queued or running question. Send a later `POST /api/helper/questions` with
`continue` set to your question ID to continue that conversation. Another
user's question and any ordinary task return the same `404` response.

Only one question can be open per user. In auth mode `none`, that limit is
shared across the install. The queue holds at most 10 waiting tasks, and each
question gets 60 seconds after it starts running. The error response `code`
values `user_busy`, `queue_full`, `helper_stopped`, and `helper_busy` identify
these refusals.
Answer speed depends on the helper's model and whether its gateway is busy.

Questions are shared data, not private conversations. They run in the
configured helper's workspace and may be readable by that agent's owner and
admins. The audit log records the caller, UI place and result, never question
or answer text. See [the security reference](../../reference/security.md#helper-questions).

## Task handoffs

Task-mode runs and persistent-agent tasks receive a handoff contract by
 default. The agent writes one Markdown file at the path in
`AGENTHIVE_HANDOFF_FILE`; AgentHive captures it when the run ends. The
contract asks the agent to write the handoff last, after its work and
validation. A request can add a short handoff-specific ask, such as “include
the pull request URL and tests run.” The ask is limited to 2 KiB of valid
UTF-8 and cannot contain NUL bytes.

The file may start with YAML front matter:

```markdown
---
outcome: completed
artifacts:
  - https://github.com/example/project/pull/12
---
## Summary
Implemented the change and ran the focused checks.
```

`outcome` may be `completed`, `partial`, `blocked`, or `failed`. Without valid
front matter, or with a missing or unknown outcome, the outcome is
`unspecified` and the file is treated as the body. `artifacts` may contain up
to 20 strings; other front matter keys are ignored. The entire file must fit
the configured limit (8 KiB by default, or 16 KiB). Invalid UTF-8, NUL bytes,
or an oversized file make the handoff `invalid`; AgentHive does not truncate
it or return its body. The limit applies to the whole file, including front
matter.

A task request can supply `handoff: {"request": "include the pull request URL"}`.
Set `handoff.enabled` to `false` to opt out for that persistent task; there
will be no contract and no file capture. A continuation can specify its own
handoff request and receives the contract again. Task-mode create and update
requests, and `POST /api/instances/{id}/rerun`, accept the equivalent
`taskHandoff` object. Omitting `enabled` means enabled; `taskHandoff.enabled:
false` opts out. The saved prompt is unchanged: the contract is appended only
to the instructions sent to the agent.

Task records include a compact `handoff` object with `state` and `outcome`;
while queued or running, state is `pending`. After a run, the state is
`submitted`, `missing`, `invalid`, or `disabled`. `outcome` describes what
the agent reports and is separate from the task's execution status. For
example, an execution can fail while the handoff outcome is `partial`.

Read a persistent task's full handoff with
`GET /api/instances/{id}/tasks/{taskId}/handoff`. It returns `200` for an
existing task, including while pending and after a missing or disabled
handoff. Its response includes `taskId`, `state`, `outcome`, `artifacts`,
`body`, `sizeBytes`, `capturedAt`, and `reason`; empty values are returned for
fields such as `body` when no body is available. An unknown task returns
`404`. The task's output remains available separately from this handoff.

For task-mode instances, `GET /api/instances/{id}/handoff` returns the
current run's handoff. Add `?run=N` to select an earlier run; `run` must be a
positive integer. `GET /api/instances/{id}/handoffs` lists retained run
summaries, newest first. Each run's record is independent, so rerunning does
not replace an earlier handoff. These routes return `404` for persistent
instances or a run with no retained record.

A parent can combine a bounded wait with a handoff read. For a persistent
child, wait on the task record, then fetch its handoff once:

```sh
curl -sS "$AH/api/instances/$CHILD_ID/tasks/$TASK_ID?wait=55" \
  -H "Authorization: Bearer $AH_TOKEN"
curl -sS "$AH/api/instances/$CHILD_ID/tasks/$TASK_ID/handoff" \
  -H "Authorization: Bearer $AH_TOKEN"
```

For a task-mode child, wait on the instance and then read its current-run
handoff from `/api/instances/$CHILD_ID/handoff`. See
[Working with agents](working-with-agents.md) for the parent and child flow.

### Finishing on handoff

Both task-mode instances and persistent-agent tasks run a watcher alongside
the agent's CLI. When the agent writes a valid handoff file and then
produces no output for 300 seconds, the watcher terminates the CLI and all
processes it started. The same applies when the task's timeout is less than
30 seconds away. This ensures a task with a valid handoff is never recorded
as timed out.

The task record includes `endedBy: "handoff"` when the watcher ended the
run. Persistent-agent tasks show this on the task record
(`GET /api/instances/{id}/tasks/{taskId}`). Task-mode instances show it on
the instance object (`taskEndedBy` field). When absent, the task ended
through a normal CLI exit. The handoff `outcome` (completed, partial,
blocked, failed) is independent of `endedBy` and indicates what the agent
reported about its work.
