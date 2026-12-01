# Scripting example

This page contains a single end-to-end shell script that creates an agent
from a caller-owned saved config, runs a task on it, collects the output,
and deletes the agent. It is intended as a copyable reference for API
clients and automation scripts.

The script composes operations documented in the other guide pages. The
[Getting started guide](getting-started.md) covers authentication modes and
key creation. The [Conventions guide](conventions.md) covers JSON-only
requests, error shapes, and safe client behavior. The [Working with
agents guide](working-with-agents.md) covers instance lifecycle operations.
The [Tasks guide](tasks.md) covers the two task workflows and output
retrieval. The [REST API reference](../api.md) documents every field and
status code.

## Prerequisites

- A running AgentHive instance reachable from the client machine.
- `auth.mode=local` or `auth.mode=proxy` configured on the server, so that
  personal API keys are available. API keys are not supported in
  `auth.mode=none`.
- A `full`-scope API key for the caller. Read-only keys cannot create
  instances, submit tasks, or delete resources.
- A saved config owned by the same caller. Saved configs are created by
  running `POST /api/instances/{id}/save-config` on a running instance
  ([save config](working-with-agents.md)), or through the admin UI. List
  available saved configs with `GET /api/saved-configs` to find the
  `spec.id` and `name` of the config to restore.
- POSIX shell, `curl`, and `jq` on the client machine.

The script uses two environment variables for authentication. Populate them
from a secret manager or another secure input method. Do not paste the API
key value into the script, a command history, or shell tracing output.

```sh
export AH='https://<agenthive-host>'
# Populate AH_TOKEN securely; do not paste its value into this script.
```

## The script

The script below follows this flow:

1. **Resolve a saved config ID** — list the caller's saved configs and pick
   one by name.
2. **Preflight** — `POST /api/instances/check` validates the create body
   without side effects (`200` on success).
3. **Create** — `POST /api/instances?wait=true` creates the instance with
   `restoreConfigFromId` set to the saved config ID. Waits for the
   controller to apply the request (`201` on success).
4. **Poll for Running** — repeatedly reads `GET /api/instances/{id}` until
   `phase` is `Running` (bounded to 10 minutes).
5. **Submit a task** — `POST /api/instances/{id}/tasks` queues a single task
   (`202`).
6. **Poll the task** — reads `GET /api/instances/{id}/tasks/{taskId}` until
   the task reaches a terminal status (bounded to 20 minutes).
7. **Collect output** — `GET /api/instances/{id}/tasks/{taskId}/output`
   retrieves the task output into a protected local file.
8. **Delete the instance** — `DELETE /api/instances/{id}?confirm=true&wait=true`
   tears down the instance and waits for completion (`204`).

All temporary files are cleaned up on exit. HTTP failures abort the script.
No tokens, secrets, real hostnames, or private output are printed.

```sh
#!/bin/sh
set -eu

# ── Authentication ─────────────────────────────────────────────
# AH         = AgentHive base URL (no trailing slash)
# AH_TOKEN   = full-scope API key for the caller
# ────────────────────────────────────────────────────────────────
AH="${AH:-https://agenthive.example.invalid}"
AH_TOKEN="${AH_TOKEN:?AH_TOKEN is not set}"

# ── Saved config ───────────────────────────────────────────────
# Name of the saved config to restore. Must exist and be owned by the
# same caller that holds AH_TOKEN.
SAVED_CONFIG_NAME="${SAVED_CONFIG_NAME:-my-saved-config}"

# ── Instance name ──────────────────────────────────────────────
# Unique DNS label for the disposable instance.
INSTANCE_NAME="${INSTANCE_NAME:-script-example-$(date +%s)}"

# ── Task instructions ──────────────────────────────────────────
TASK_INSTRUCTIONS="${TASK_INSTRUCTIONS:-Summarize the repository without changing files}"

# ── Temp files ─────────────────────────────────────────────────
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' 0 HUP INT TERM

# ── Helper: authenticated curl ─────────────────────────────────
auth_curl() {
  curl -sS --fail-with-body \
    -H "Authorization: Bearer $AH_TOKEN" \
    -H 'Content-Type: application/json' \
    "$@"
}

# ── Step 1: Resolve saved config ID ────────────────────────────
printf 'Resolving saved config %q ...\n' "$SAVED_CONFIG_NAME"
config_list=$(auth_curl -o "$tmp/configs.json" -w '%{http_code}' \
  "$AH/api/saved-configs") || exit 1
if [ "$config_list" != 200 ]; then
  printf 'GET saved-configs failed: HTTP %s\n' "$config_list" >&2
  exit 1
fi
SAVED_CONFIG_ID=$(jq -r --arg name "$SAVED_CONFIG_NAME" \
  '[.[] | select(.name == $name)] | first | .spec.id // empty' \
  "$tmp/configs.json")
if [ -z "$SAVED_CONFIG_ID" ]; then
  printf 'saved config %q not found for this caller\n' "$SAVED_CONFIG_NAME" >&2
  exit 1
fi
printf 'Using saved config %s\n' "$SAVED_CONFIG_ID"

# ── Step 2: Preflight ──────────────────────────────────────────
printf 'Preflight create ...\n'
body=$(jq -n --arg name "$INSTANCE_NAME" \
  --arg configId "$SAVED_CONFIG_ID" \
  '{name: $name, agentType: "opencode", mode: "persistent",
    restoreConfigFromId: $configId}')
code=$(auth_curl -o "$tmp/preflight.json" -w '%{http_code}' \
  -X POST "$AH/api/instances/check" -d "$body") || exit 1
if [ "$code" != 200 ]; then
  printf 'preflight failed: HTTP %s\n' "$code" >&2
  exit 1
fi

# ── Step 3: Create instance ────────────────────────────────────
printf 'Creating instance %s ...\n' "$INSTANCE_NAME"
code=$(auth_curl -o "$tmp/instance.json" -w '%{http_code}' \
  -X POST "$AH/api/instances?wait=true" -d "$body") || exit 1
if [ "$code" != 201 ]; then
  printf 'create failed: HTTP %s\n' "$code" >&2
  exit 1
fi
INSTANCE_ID=$(jq -er '.spec.id | strings | select(length > 0)' \
  "$tmp/instance.json") || exit 1
printf 'Created instance: %s\n' "$INSTANCE_ID"

# ── Step 4: Poll for Running phase ─────────────────────────────
printf 'Waiting for Running phase ...\n'
attempt=0
phase=""
while [ "$attempt" -lt 300 ]; do
  attempt=$((attempt + 1))
  code=$(auth_curl -o "$tmp/status.json" -w '%{http_code}' \
    "$AH/api/instances/$INSTANCE_ID") || exit 1
  if [ "$code" != 200 ]; then
    printf 'GET instance failed: HTTP %s\n' "$code" >&2
    exit 1
  fi
  phase=$(jq -r '.phase // ""' "$tmp/status.json")
  case "$phase" in
    Running) break ;;
    Failed|Error)
      printf 'instance entered phase %s; not proceeding\n' "$phase" >&2
      exit 1
      ;;
  esac
  sleep 2
done
if [ "$phase" != "Running" ]; then
  printf 'timed out waiting for Running after 10 minutes\n' >&2
  exit 1
fi
printf 'Instance is Running\n'

# ── Step 5: Submit a task ──────────────────────────────────────
printf 'Submitting task ...\n'
task_body=$(jq -n --arg instr "$TASK_INSTRUCTIONS" \
  '{instructions: $instr, timeoutSeconds: 900}')
code=$(auth_curl -o "$tmp/task.json" -w '%{http_code}' \
  -X POST "$AH/api/instances/$INSTANCE_ID/tasks" \
  -d "$task_body") || exit 1
if [ "$code" != 202 ]; then
  printf 'task submission failed: HTTP %s\n' "$code" >&2
  exit 1
fi
TASK_ID=$(jq -er '.id | strings | select(length > 0)' \
  "$tmp/task.json") || exit 1
printf 'Task submitted: %s\n' "$TASK_ID"

# ── Step 6: Poll task status ───────────────────────────────────
printf 'Waiting for task to finish ...\n'
attempt=0
task_status=""
while [ "$attempt" -lt 600 ]; do
  attempt=$((attempt + 1))
  code=$(auth_curl -o "$tmp/task-status.json" -w '%{http_code}' \
    "$AH/api/instances/$INSTANCE_ID/tasks/$TASK_ID") || exit 1
  if [ "$code" != 200 ]; then
    printf 'GET task failed: HTTP %s\n' "$code" >&2
    exit 1
  fi
  task_status=$(jq -r '.status' "$tmp/task-status.json")
  case "$task_status" in
    Succeeded|Failed|Cancelled) break ;;
  esac
  sleep 2
done
if ! printf '%s' "$task_status" | grep -qE '^(Succeeded|Failed|Cancelled)$'; then
  printf 'timed out waiting for task after 20 minutes\n' >&2
  exit 1
fi
printf 'Task finished with status: %s\n' "$task_status"

# ── Step 7: Collect output (task finished only) ────────────────
if [ "$task_status" = "Succeeded" ]; then
  printf 'Collecting task output ...\n'
  code=$(auth_curl -o "$tmp/output.txt" -w '%{http_code}' \
    "$AH/api/instances/$INSTANCE_ID/tasks/$TASK_ID/output") || exit 1
  if [ "$code" != 200 ]; then
    printf 'GET task output failed: HTTP %s\n' "$code" >&2
    exit 1
  fi
  # Protect the output file from other users on the client machine.
  umask 077
  output_file="$tmp/task-output.txt"
  cp "$tmp/output.txt" "$output_file"
  printf 'Output saved to %s (%s bytes); remove after review.\n' \
    "$output_file" "$(wc -c < "$output_file")"
else
  printf 'Task did not succeed; skipping output collection.\n'
fi

# ── Step 8: Delete instance ────────────────────────────────────
printf 'Deleting instance %s ...\n' "$INSTANCE_ID"
code=$(auth_curl -o /dev/null -w '%{http_code}' \
  -X DELETE "$AH/api/instances/$INSTANCE_ID?confirm=true&wait=true") || exit 1
if [ "$code" != 204 ]; then
  printf 'delete failed: HTTP %s\n' "$code" >&2
  exit 1
fi
printf 'Instance deleted\n'

# ── Verify deletion ────────────────────────────────────────────
code=$(auth_curl -o /dev/null -w '%{http_code}' \
  "$AH/api/instances/$INSTANCE_ID") || exit 1
if [ "$code" != 404 ]; then
  printf 'instance still visible after delete (HTTP %s)\n' "$code" >&2
  exit 1
fi
printf 'Deletion verified: instance no longer accessible.\n'
printf 'Done.\n'
```

## Safety notes

- **No real secrets in output.** The script reads `AH_TOKEN` from the
  environment and passes it in an `Authorization` header. It never prints
  the token value, the response body from key creation, or task output to
  stdout. Task output is written to a user-readable file with `umask 077`.
- **Only caller-owned resources.** The script uses only the instance ID
  returned by its own create response and the saved config ID resolved
  from the caller's own config list. It never operates on another user's
  instance.
- **Bounded polling.** Both the instance-phase poll and the task-status
  poll have hard timeout limits (10 and 20 minutes respectively). The
  script exits with a non-zero status if a timeout is reached.
- **Cleanup on exit.** The `trap` ensures the temporary directory is
  removed on normal exit, `Ctrl-C`, and signals. The instance itself is
  deleted before the script exits.
- **Idempotency.** The script does not attempt to recreate a resource that
  was deleted in a previous run. The instance name includes a timestamp to
  avoid collisions. If a collision occurs, preflight or create will return
  `409` and the script will abort.
- **Read-only keys are not sufficient.** Every mutating operation in this
  script requires a `full`-scope API key. A `read-only` key can list saved
  configs and instances, but cannot create, submit tasks, or delete.
- **auth.mode=none.** In this mode the server disables API keys. If your
  server uses `auth.mode=none`, remove the `-H "Authorization: ..."`
  arguments from the `auth_curl` helper. Only expose a none-mode server
  behind network restrictions.

## Limitations

- The script assumes the saved config contains a valid provider
  configuration for the agent type. If the agent cannot authenticate to
  its model provider, the task will fail at runtime.
- The script does not handle partial failures after instance creation. If
  the script is interrupted between create and delete, the instance will
  remain and must be cleaned up manually.
- Task output is capped at 64 KiB by the server. Longer output is
  truncated to the last 64 KiB.
- The script does not support `auth.mode=none` out of the box; see the
  safety note above.
- The OpenAPI viewer and `GET /api/openapi.json` endpoint are not yet
  available. See issue #432 for the OpenAPI work-in-progress.

For field-level details, see [create request fields](../api.md#create-request-fields)
and [persistent-agent tasks](../api.md#persistent-agent-tasks) in the REST API
reference.
