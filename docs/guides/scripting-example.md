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
- AgentHive configured with `auth.mode=local`, `auth.mode=proxy`, or
  `auth.mode=none`. Local and proxy modes require a `full`-scope API key;
  `none` mode requires no token because the server accepts every caller as an
  administrator. Read-only keys cannot create instances, submit tasks, or
  delete resources.
- A saved config owned by the same caller. Saved configs are created by
  running `POST /api/instances/{id}/save-config` on a running instance
  ([save config](../api.md#post-apiinstancesidsave-config)), or through the
  admin UI. List available saved configs with `GET /api/saved-configs`; each
  item has top-level `id`, `name`, `owner`, and `agentType` fields. The script
  requires exactly one config matching the selected name and OpenCode type.
- A configured AgentHive LLM gateway and caller-accessible environment
  credential containing its provider key. Set `LLM_BASE_URL` and `LLM_MODEL`
  to the gateway URL and model; supply the credential ID as
  `LLM_ENV_CREDENTIAL_ID`. The script attaches it as `LLM_API_KEY` and never
  reads or prints its secret value. This provides noninteractive provider
  authentication; OpenCode saved configs do not include login/session state.
- POSIX shell, `curl`, and `jq` on the client machine.

The script uses environment variables for API authentication, gateway
configuration, config selection, and credential ID. In local or proxy mode,
populate the API key from a secret manager or another secure input method.
Do not paste it into the script, a command history, or shell tracing output.
The provider secret is stored in an AgentHive credential; only its ID is
passed in the create request. In `auth.mode=none`, leave `AH_TOKEN` unset;
the script will skip all `Authorization` headers automatically.

OpenCode saved configs contain provider configuration files only; they do not
contain OpenCode login/session credentials. The script configures the supported
AgentHive LLM gateway provider and attaches its key through the credential ID;
see [OpenCode credentials](../create-edit-agent.md#llm-gateway-credential-names).

```sh
export AH='https://<agenthive-host>'
# For local/proxy auth, populate AH_TOKEN securely. Leave it unset for none mode.
# AUTH_MODE defaults to local; set it to none only when the server uses auth.mode=none.
```

## The script

The task-status retry is a temporary workaround for the post-submission
visibility gap tracked in [#501](https://github.com/vadimzharov/agenthive/issues/501).
It retries only `404`, stops after 10 retries (20 seconds), and treats a still-missing
task as a failure so the normal instance cleanup runs; all other HTTP errors fail
immediately.

The script below follows this flow:

1. **Resolve a saved config ID** — list configs and select one matching the
   name, OpenCode type, and authenticated caller subject. Non-admin lists are
   already owner-filtered; this additional owner check also protects admin
   callers from selecting another user's config. Multiple matching configs
   are rejected rather than selected arbitrarily.
2. **Preflight** — `POST /api/instances/check` validates the create body
   without side effects (`200` on success).
3. **Create** — `POST /api/instances` creates the instance asynchronously
   (`202 Accepted`). The response body contains the instance ID and a
   `requestId`. Then poll `GET /api/instances/{id}` until
   `observedRequestId` matches the `requestId` (bounded to 10 minutes),
   check `applyError` is empty, and confirm `phase` is `Running`.
5. **Submit a task** — `POST /api/instances/{id}/tasks` queues a single task
   (`202`).
6. **Poll the task** — reads `GET /api/instances/{id}/tasks/{taskId}` until
   the task reaches a terminal status (bounded to 20 minutes). The first
   status read retries `404` up to 10 times at two-second intervals to cover
   a brief post-submission visibility delay; other HTTP errors fail immediately.
7. **Collect output** — `GET /api/instances/{id}/tasks/{taskId}/output`
   retrieves the task output into a newly created, protected local file.
8. **Delete the instance** — `DELETE /api/instances/{id}?confirm=true`
   initiates asynchronous deletion (`202`). Then poll
   `GET /api/instances/{id}` until it returns `404` (bounded to 10 minutes),
   confirming all namespaces are gone.

Temporary request files are cleaned up on exit. Once the create response
provides an instance ID, the script attempts bounded best-effort deletion on
normal exit, task failure, timeout, or interruption. The cleanup DELETE is
asynchronous (`202`) followed by bounded polling for `404`. If deletion fails
or times out, the script prints the instance ID and the manual cleanup
command. If create times out before the ID is known, inspect the instance list
for the unique name and clean up any instance created by that request. HTTP
status codes are checked explicitly, including the expected final `404`. No
tokens, secrets, real hostnames, or private output are printed.

```sh
#!/bin/sh
set -eu

# ── Authentication ─────────────────────────────────────────────
# AH         = AgentHive base URL (no trailing slash)
# AH_TOKEN   = full-scope API key for the caller (required for local/proxy)
# AUTH_MODE  = auth mode: local, proxy, or none (default: local)
# ────────────────────────────────────────────────────────────────
AH="${AH:-https://agenthive.example.invalid}"
AUTH_MODE="${AUTH_MODE:-local}"
if [ "$AUTH_MODE" = none ]; then
  AH_TOKEN=
else
  AH_TOKEN="${AH_TOKEN:?AH_TOKEN is not set}"
fi

# ── Saved config ───────────────────────────────────────────────
# Name of the saved config to restore. Must exist and be owned by the
# same caller subject (returned by GET /api/auth/me).
SAVED_CONFIG_NAME="${SAVED_CONFIG_NAME:-my-saved-config}"

# ── Output file ────────────────────────────────────────────────
# Choose a new path outside the temporary working directory.
OUTPUT_FILE="${OUTPUT_FILE:-$PWD/task-output-$(date +%s).txt}"
if [ -e "$OUTPUT_FILE" ]; then
  printf 'output path already exists: %s\n' "$OUTPUT_FILE" >&2
  exit 1
fi

# ── Instance name ──────────────────────────────────────────────
# Unique DNS label for the disposable instance.
INSTANCE_NAME="${INSTANCE_NAME:-script-example-$(date +%s)}"

# ── Task instructions ──────────────────────────────────────────
TASK_INSTRUCTIONS="${TASK_INSTRUCTIONS:-Summarize the repository without changing files}"

# ── Provider credential ────────────────────────────────────────
# ID of a caller-accessible env credential containing LLM_API_KEY.
LLM_ENV_CREDENTIAL_ID="${LLM_ENV_CREDENTIAL_ID:?LLM_ENV_CREDENTIAL_ID is not set}"
LLM_BASE_URL="${LLM_BASE_URL:?LLM_BASE_URL is not set}"
LLM_MODEL="${LLM_MODEL:?LLM_MODEL is not set}"

# ── Temp files ─────────────────────────────────────────────────
umask 077
tmp=$(mktemp -d)
INSTANCE_ID=
TASK_STATUS=unknown
DELETED=0
TASK_FAILED=0
OUTPUT_CREATED=0
OUTPUT_READY=0
cleanup() {
  status=$?
  trap - 0 HUP INT TERM
  if [ "$TASK_FAILED" -eq 1 ]; then
    printf 'Task ended with status %s; not collecting output.\n' "$TASK_STATUS" >&2
  fi
  if [ "$OUTPUT_CREATED" -eq 1 ] && [ "$OUTPUT_READY" -ne 1 ]; then
    rm -f "$OUTPUT_FILE"
  fi
  if [ -n "$INSTANCE_ID" ] && [ "$DELETED" -ne 1 ]; then
    printf 'Attempting best-effort cleanup for instance %s ...\n' "$INSTANCE_ID" >&2
    if [ "$AUTH_MODE" = none ]; then
      code=$(curl -sS --connect-timeout 10 --max-time 30 -o /dev/null -w '%{http_code}' \
        -X DELETE "$AH/api/instances/$INSTANCE_ID?confirm=true") || code=000
    else
      code=$(curl -sS --connect-timeout 10 --max-time 30 -o /dev/null -w '%{http_code}' \
        -H "Authorization: Bearer $AH_TOKEN" \
        -X DELETE "$AH/api/instances/$INSTANCE_ID?confirm=true") || code=000
    fi
    if [ "$code" = 202 ]; then
      # Async delete accepted; poll for 404 with bounded timeout.
      _attempt=0
      while [ "$_attempt" -lt 30 ]; do
        _attempt=$((_attempt + 1))
        if [ "$AUTH_MODE" = none ]; then
          _code=$(curl -sS --connect-timeout 10 --max-time 10 -o /dev/null -w '%{http_code}' \
            "$AH/api/instances/$INSTANCE_ID") || _code=000
        else
          _code=$(curl -sS --connect-timeout 10 --max-time 10 -o /dev/null -w '%{http_code}' \
            -H "Authorization: Bearer $AH_TOKEN" \
            "$AH/api/instances/$INSTANCE_ID") || _code=000
        fi
        if [ "$_code" = 404 ]; then
          DELETED=1
          break
        fi
        sleep 2
      done
    elif [ "$code" = 404 ]; then
      DELETED=1
    fi
    if [ "$DELETED" -ne 1 ]; then
      if [ "$AUTH_MODE" = none ]; then
        printf 'Automatic cleanup failed (HTTP %s). Manually run: curl -X DELETE "%s/api/instances/%s?confirm=true"\n' \
          "$code" "$AH" "$INSTANCE_ID" >&2
      else
        printf 'Automatic cleanup failed (HTTP %s). Manually run: curl -X DELETE "%s/api/instances/%s?confirm=true" -H "Authorization: Bearer $AH_TOKEN"\n' \
          "$code" "$AH" "$INSTANCE_ID" >&2
      fi
    fi
  fi
  rm -rf "$tmp"
  exit "$status"
}
trap cleanup 0
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

# ── Helper: authenticated curl ─────────────────────────────────
auth_curl() {
  if [ "$AUTH_MODE" = none ]; then
    curl -sS --connect-timeout 10 --max-time 30 \
      -H 'Content-Type: application/json' "$@"
  else
    curl -sS --connect-timeout 10 --max-time 30 \
      -H "Authorization: Bearer $AH_TOKEN" \
      -H 'Content-Type: application/json' "$@"
  fi
}

# ── Step 1: Resolve saved config ID ────────────────────────────
printf 'Resolving saved config %s ...\n' "$SAVED_CONFIG_NAME"
code=$(auth_curl -o "$tmp/me.json" -w '%{http_code}' "$AH/api/auth/me")
if [ "$code" != 200 ]; then
  printf 'GET auth/me failed: HTTP %s\n' "$code" >&2
  exit 1
fi
CALLER_SUBJECT=$(jq -er '.subject | strings | select(length > 0)' "$tmp/me.json")
code=$(auth_curl -o "$tmp/configs.json" -w '%{http_code}' \
  "$AH/api/saved-configs")
if [ "$code" != 200 ]; then
  printf 'GET saved-configs failed: HTTP %s\n' "$code" >&2
  exit 1
fi
SAVED_CONFIG_MATCHES=$(jq -r --arg name "$SAVED_CONFIG_NAME" \
  --arg subject "$CALLER_SUBJECT" \
  '[.[] | select(.name == $name and .agentType == "opencode" and .owner == $subject and (.id | type == "string") and (.id | length > 0))] | length' \
  "$tmp/configs.json")
if [ "$SAVED_CONFIG_MATCHES" != 1 ]; then
  printf 'expected exactly one caller-owned OpenCode config named %s; found %s\n' \
    "$SAVED_CONFIG_NAME" "$SAVED_CONFIG_MATCHES" >&2
  exit 1
fi
SAVED_CONFIG_ID=$(jq -r --arg name "$SAVED_CONFIG_NAME" \
  --arg subject "$CALLER_SUBJECT" \
  '[.[] | select(.name == $name and .agentType == "opencode" and .owner == $subject)][0].id' \
  "$tmp/configs.json")
printf 'Using saved config %s\n' "$SAVED_CONFIG_ID"

# ── Step 2: Preflight ──────────────────────────────────────────
printf 'Preflight create ...\n'
body=$(jq -n --arg name "$INSTANCE_NAME" \
  --arg configId "$SAVED_CONFIG_ID" \
  --arg credentialId "$LLM_ENV_CREDENTIAL_ID" \
  --arg baseUrl "$LLM_BASE_URL" --arg model "$LLM_MODEL" \
  '{name: $name, agentType: "opencode", mode: "persistent",
    llmBaseUrl: $baseUrl, llmModels: [$model],
    llmSetDefault: true, restoreConfigFromId: $configId,
    envCredentialIds: [$credentialId]}')
code=$(auth_curl -o "$tmp/preflight.json" -w '%{http_code}' \
  -X POST "$AH/api/instances/check" -d "$body")
if [ "$code" != 200 ]; then
  printf 'preflight failed: HTTP %s\n' "$code" >&2
  exit 1
fi

# ── Step 3: Create instance (async) ────────────────────────────
printf 'Creating instance %s ...\n' "$INSTANCE_NAME"
code=$(auth_curl -o "$tmp/instance.json" -w '%{http_code}' \
  -X POST "$AH/api/instances" -d "$body") || {
  printf 'create request failed or timed out before its instance ID was known; inspect instances named %s and clean up any created by this request\n' \
    "$INSTANCE_NAME" >&2
  exit 1
}
if [ "$code" != 202 ]; then
  printf 'create failed: HTTP %s; no instance ID was returned, inspect instances named %s for a possibly created resource\n' \
    "$code" "$INSTANCE_NAME" >&2
  exit 1
fi
INSTANCE_ID=$(jq -er '.spec.id | strings | select(length > 0)' \
  "$tmp/instance.json") || {
  printf 'create response had no instance ID; inspect instances named %s for a possibly created resource\n' \
    "$INSTANCE_NAME" >&2
  exit 1
}
REQUEST_ID=$(jq -er '.requestId | strings | select(length > 0)' \
  "$tmp/instance.json") || {
  printf 'create response had no requestId\n' >&2
  exit 1
}
printf 'Created instance: %s (requestId: %s)\n' "$INSTANCE_ID" "$REQUEST_ID"

# ── Step 4: Poll for apply complete + Running phase ────────────
printf 'Waiting for instance to be Running ...\n'
attempt=0
phase=""
while [ "$attempt" -lt 300 ]; do
  attempt=$((attempt + 1))
  code=$(auth_curl -o "$tmp/status.json" -w '%{http_code}' \
    "$AH/api/instances/$INSTANCE_ID")
  if [ "$code" != 200 ]; then
    printf 'GET instance failed: HTTP %s\n' "$code" >&2
    exit 1
  fi
  observed=$(jq -r '.observedRequestId // ""' "$tmp/status.json")
  if [ "$observed" = "$REQUEST_ID" ]; then
    apply_error=$(jq -r '.applyError // ""' "$tmp/status.json")
    if [ -n "$apply_error" ]; then
      printf 'apply failed: %s\n' "$apply_error" >&2
      exit 1
    fi
  fi
  phase=$(jq -r '.phase // ""' "$tmp/status.json")
  case "$phase" in
    Running) break ;;
    Failed|Error|Deleting)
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
  -d "$task_body")
if [ "$code" != 202 ]; then
  printf 'task submission failed: HTTP %s\n' "$code" >&2
  exit 1
fi
TASK_ID=$(jq -er '.id | strings | select(length > 0)' \
  "$tmp/task.json") || {
  printf 'task response had no task ID; instance cleanup will run automatically\n' >&2
  exit 1
}
printf 'Task submitted: %s\n' "$TASK_ID"

# ── Step 6: Poll task status ───────────────────────────────────
printf 'Waiting for task to finish ...\n'
attempt=0
task_status=""
task_seen=0
missing_retries=0
while [ "$attempt" -lt 600 ]; do
  attempt=$((attempt + 1))
  code=$(auth_curl -o "$tmp/task-status.json" -w '%{http_code}' \
    "$AH/api/instances/$INSTANCE_ID/tasks/$TASK_ID")
  if [ "$code" = 404 ] && [ "$task_seen" -eq 0 ] && [ "$missing_retries" -lt 10 ]; then
    missing_retries=$((missing_retries + 1))
    sleep 2
    continue
  fi
  if [ "$code" != 200 ]; then
    if [ "$code" = 404 ]; then
      TASK_FAILED=1
      TASK_STATUS=Missing
      printf 'task %s remained unavailable (HTTP 404) after %s retries; submission was accepted but its status never became visible\n' \
        "$TASK_ID" "$missing_retries" >&2
    else
      printf 'GET task failed: HTTP %s\n' "$code" >&2
    fi
    exit 1
  fi
  task_seen=1
  TASK_STATUS=$(jq -r '.status' "$tmp/task-status.json")
  task_status=$TASK_STATUS
  case "$task_status" in
    Succeeded|Failed|Cancelled) break ;;
  esac
  sleep 2
done
if ! printf '%s' "$task_status" | grep -qE '^(Succeeded|Failed|Cancelled)$'; then
  task_status=TimedOut
  TASK_FAILED=1
  printf 'timed out waiting for task after 20 minutes\n' >&2
  exit 1
fi
printf 'Task finished with status: %s\n' "$task_status"
if [ "$task_status" != "Succeeded" ]; then
  TASK_FAILED=1
  exit 1
fi

# ── Step 7: Collect output (task finished only) ────────────────
if [ "$task_status" = "Succeeded" ]; then
  printf 'Collecting task output ...\n'
  code=$(auth_curl -o "$tmp/output.txt" -w '%{http_code}' \
    "$AH/api/instances/$INSTANCE_ID/tasks/$TASK_ID/output")

  if [ "$code" != 200 ]; then
    printf 'GET task output failed: HTTP %s\n' "$code" >&2
    exit 1
  fi
  # Create the protected caller-selected path without replacing an existing file.
  ( set -C; : > "$OUTPUT_FILE" ) || {
    printf 'output path appeared during the run; refusing to overwrite: %s\n' "$OUTPUT_FILE" >&2
    exit 1
  }
  OUTPUT_CREATED=1
  cp "$tmp/output.txt" "$OUTPUT_FILE"
  OUTPUT_READY=1
  printf 'Output saved to %s (%s bytes).\n' \
    "$OUTPUT_FILE" "$(wc -c < "$OUTPUT_FILE")"
else
  printf 'Task did not succeed; skipping output collection.\n'
fi

# ── Step 8: Delete instance (async) ────────────────────────────
printf 'Deleting instance %s ...\n' "$INSTANCE_ID"
code=$(auth_curl -o /dev/null -w '%{http_code}' \
  -X DELETE "$AH/api/instances/$INSTANCE_ID?confirm=true")
if [ "$code" != 202 ]; then
  printf 'delete request failed: HTTP %s\n' "$code" >&2
  exit 1
fi

# ── Poll for deletion (404) ────────────────────────────────────
attempt=0
while [ "$attempt" -lt 300 ]; do
  attempt=$((attempt + 1))
  code=$(auth_curl -o /dev/null -w '%{http_code}' \
    "$AH/api/instances/$INSTANCE_ID")
  if [ "$code" = 404 ]; then
    break
  fi
  sleep 2
done
if [ "$code" != 404 ]; then
  printf 'timed out waiting for instance deletion after 10 minutes\n' >&2
  exit 1
fi
DELETED=1
printf 'Instance deleted and verified.\n'
printf 'Done.\n'
```

## Safety notes

- **No real secrets in output.** In local or proxy mode, the script reads
  `AH_TOKEN` from the environment and passes it in an `Authorization` header.
  In `none` mode no token is required and no `Authorization` header is sent.
  The script never prints the token value, provider secret, or task output to
  stdout. Task output is written to a new caller-selected file with
  `umask 077`; an existing path is never overwritten.
- **Only caller-owned resources.** In local/proxy mode, the script filters
  saved configs by the authenticated subject. In `none` mode, the server
  returns all configs; some may have been created while the server used a
  different auth mode and therefore carry a non-`none:` owner. The script
  filters by the subject returned from `GET /api/auth/me` in all modes, so it
  only selects configs owned by the current caller. The script uses only the
  instance ID returned by its own create response and never operates on
  another user's config or instance.
- **Bounded polling.** The instance-phase and task-status polls have hard
  timeouts (10 and 20 minutes respectively). After submission, only a task
  status `404` is retried, for at most 10 retries at two-second intervals. A
  persistent `404` or any other HTTP error fails with a non-zero status and
  attempts cleanup of the created instance.
- **Best-effort instance cleanup.** After the create response supplies an
  ID, the exit/signal trap attempts a bounded DELETE for that ID only. A
  failed deletion prints the ID and a manual cleanup command. A create
  timeout before the ID is known cannot be cleaned automatically; inspect
  instances matching the unique name before manual cleanup.
- **Idempotency.** The script does not attempt to recreate a resource that
  was deleted in a previous run. The instance name includes a timestamp to
  avoid collisions. If a collision occurs, preflight or create will return
  `409` and the script will abort.
- **Read-only keys are not sufficient.** Every mutating operation in this
  script requires a `full`-scope API key. A `read-only` key can list saved
  configs and instances, but cannot create, submit tasks, or delete.
- **auth.mode=none.** In this mode the server disables API keys and
  authenticates every caller as an administrator. Set `AUTH_MODE=none` and
  leave `AH_TOKEN` unset; the script will skip all `Authorization` headers
  automatically. Only expose a none-mode server behind network restrictions.

## Limitations

- The script assumes the saved config contains valid provider configuration
  and the agent has a supported provider credential attached. OpenCode saved
  configs do not preserve login/session state. If provider authentication is
  unavailable, the task will fail; after an ID is returned, the exit trap
  attempts cleanup, with manual cleanup required if that request also fails.
- If create times out before the response ID is known, automatic cleanup is
  not possible. Inspect instances with the unique `INSTANCE_NAME` and delete
  only the resource confirmed to have been created by this invocation.
- Task output is capped at 64 KiB by the server. Longer output is
  truncated to the last 64 KiB.
- `GET /api/openapi.json` serves the current incomplete OpenAPI spec. Full
  route coverage and the interactive OpenAPI viewer are still in progress;
  use the [REST API reference](../api.md) for complete route documentation.

For field-level details, see [create request fields](../api.md#create-request-fields)
and [persistent-agent tasks](../api.md#persistent-agent-tasks) in the REST API
reference.
