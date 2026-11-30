# Working with agents

This guide walks through creating, checking, monitoring, editing, stopping,
starting, and deleting an AgentHive instance through the REST API. The
[REST API reference](../api.md) documents every field and response. The
[getting-started guide](getting-started.md) covers authentication setup and
the [conventions guide](conventions.md) covers safe client behavior.

## Set up an authenticated client

Replace the base URL placeholder with the URL provided by your administrator.
Set `AH_TOKEN` from a secret manager or another secure input method. Do not
put a token in a command, URL, checked-in file, or shell tracing output.

```sh
export AH='https://<agenthive-host>'
# Populate AH_TOKEN securely; do not paste its value into this script.
```

In `auth.mode=local` or `auth.mode=proxy`, use a `full` API key for preflight
and every write below. A `read-only` key can read the instance list and
individual instances, but cannot preflight or mutate. The key acts as its
owner: a non-admin can create and operate on their own instances only. Use
the instance ID returned by your own create request, never an ID copied from
another user's output. In `auth.mode=none`, omit the Authorization header;
requests have admin access, so the service must be suitably restricted. In
proxy mode, send requests through the identity path configured by the
administrator. Do not invent or forward identity headers yourself.
Full scope does not bypass role-based field or capability gating; a write to
a disallowed field may return `403 Forbidden`.

The examples below assume local/proxy API-key authentication and a POSIX shell
with `curl` and `jq`. In each request, the header reads the token from the
environment; it does not print the value. For `auth.mode=none`, remove each
`-H "Authorization: Bearer $AH_TOKEN"` argument. For proxy mode, use the
administrator-configured identity path instead.

## Check and create an instance

Preflight uses the same body as create, runs fast validation, and makes no
changes. A full API key is required. Success is `200 OK`; validation errors
are `400`, and name conflicts are `409`.

```sh
curl -sS -X POST "$AH/api/instances/check" \
  -H "Authorization: Bearer $AH_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"<your-instance-name>","agentType":"claude","mode":"persistent","capabilities":{"k8s-awareness":{}}}'
```

Create only after a successful check. The example uses a placeholder name;
choose a unique DNS label. `capabilities` is a map keyed by capability ID,
as shown above. Read `GET /api/capabilities` to discover the catalog,
settings, and caller-specific availability; do not use the removed flat
capability fields. Only `name` is required. Set optional fields such as
`agentType`, `mode`, `repos`, and credential IDs to values available to the
current caller. Credentials must be accessible to that caller.

```sh
curl -sS -X POST "$AH/api/instances" \
  -H "Authorization: Bearer $AH_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"<your-instance-name>","agentType":"claude","mode":"persistent","capabilities":{"k8s-awareness":{}}}'
```

Create normally returns `202 Accepted` with an instance object and a
`requestId`. Save its `spec.id` and `requestId` from the response. With
`?wait=true`, create waits and returns `201 Created` when provisioning
succeeds. Validation errors return `400`; an existing name returns `409`.
An accepted create may later fail: inspect `applyError` after the request is
observed.

## Read status and follow an accepted change

Use the ID from your create response. A caller only sees instances it may
access; an inaccessible or missing instance returns `404`. The GET response
is `200 OK`. The `requestId` identifies the latest accepted change;
`observedRequestId` identifies the latest change the controller finished
applying. A change is complete when these values match, and `applyError` tells
whether it succeeded.

The following shell fragment safely polls the instance created above. It
does not enable shell tracing or print the Authorization header, fails on
HTTP errors, and targets only the ID returned by your own create response.
Set `INSTANCE_ID` and `REQUEST_ID` from the create response in your client;
do not substitute an ID from another user's instance.

```sh
INSTANCE_ID='<instance-id-from-your-create-response>'
REQUEST_ID='<request-id-from-your-create-response>'
status_file=$(mktemp)
trap 'rm -f "$status_file"' EXIT HUP INT TERM
while :; do
  http_status=$(curl -sS -o "$status_file" -w '%{http_code}' "$AH/api/instances/$INSTANCE_ID" \
    -H "Authorization: Bearer $AH_TOKEN")
  if [ "$http_status" != 200 ]; then
    printf 'GET instance failed with HTTP %s\n' "$http_status" >&2
    exit 1
  fi
  observed=$(jq -r '.observedRequestId // ""' "$status_file")
  if [ "$observed" = "$REQUEST_ID" ]; then
    jq '{phase, requestId, observedRequestId, applyError}' "$status_file"
    break
  fi
  sleep 2
done
```

For a simple status read at any later time:

```sh
curl -sS "$AH/api/instances/$INSTANCE_ID" \
  -H "Authorization: Bearer $AH_TOKEN" \
  | jq '{spec: {id: .spec.id, name: .spec.name, mode: .spec.mode}, phase, requestId, observedRequestId, applyError}'
```

## Edit a persistent agent

Persistent instances can be edited with `PUT /api/instances/{id}`. Updates
are merges: omitted fields stay unchanged; supplied lists replace the whole
list; capability entries merge, and `null` removes an entry. Here is a
complete example that updates the resource request and enables the browser
capability using the capabilities map:

```sh
curl -sS -X PUT "$AH/api/instances/$INSTANCE_ID" \
  -H "Authorization: Bearer $AH_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"resourceRequestsCpu":"500m","capabilities":{"browser":{"web":{"external":false}}}}'
```

An asynchronous update returns `202 Accepted` with a new `requestId`; follow
that ID using the polling procedure above. Add `?wait=true` to wait for
completion; a successful update then returns `200 OK`. Validation errors
return `400`, an inaccessible or missing instance returns `404`, and an
instance still being created returns `409`. Pod-affecting changes may set
`restartPending`; restart the instance when appropriate for the change.
Task-mode instances cannot be edited.

## Stop and start a persistent agent

Stop and start requests have no body. They return `202 Accepted`; poll the
instance until its phase is `Stopped` or `Running`. The transition phases are
`Stopping` and `Starting`. A successful GET returns `200 OK`. Task-mode and
still-provisioning instances cannot be stopped or started, and repeating a
request when already in the target state returns `409`.

```sh
curl -sS -X POST "$AH/api/instances/$INSTANCE_ID/stop" \
  -H "Authorization: Bearer $AH_TOKEN"

curl -sS -X POST "$AH/api/instances/$INSTANCE_ID/start" \
  -H "Authorization: Bearer $AH_TOKEN"
```

Stop cancels active and queued persistent-agent tasks, scales supported
workloads down, and retains instance data. Start reapplies the current chart
and restores stopped workloads. Stop does not delete the instance or its
volumes.

## Task-mode restrictions

Task mode is a one-shot run configured at creation with `mode: "task"` and
required `taskInstructions`. It is not a persistent agent: instance updates,
restart, stop, and start are unavailable. Use the task-specific routes to
rerun a finished task or inspect task output; see [persistent-agent tasks in
the REST API reference](../api.md#persistent-agent-tasks) for the separate
task routes and lifecycle details. Capabilities still belong in the
`capabilities` map, and each capability's catalog metadata determines whether
it supports task mode.

## Deletion protection and deletion

When `spec.deletionProtection` is enabled, API deletion returns `409` and
does not start teardown. An owner or admin can turn it off with this
complete request; success returns `200 OK`:

```sh
curl -sS -X PUT "$AH/api/instances/$INSTANCE_ID/deletion-protection" \
  -H "Authorization: Bearer $AH_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"enabled":false}'
```

Deletion requires the explicit `confirm=true` query parameter. The default
volume retention policy deletes the instance namespace and its PVCs,
including workspace and configuration data. Check the instance and its
retention policy before continuing. An asynchronous delete returns
`202 Accepted`; the instance stays visible in `Deleting` until its namespaces
are gone. Poll `GET /api/instances/{id}` until it returns `404`. With
`?wait=true`, the delete waits for namespace termination and returns
`204 No Content`. Without `confirm=true`, deletion returns `400`; a missing
instance returns `404`.

```sh
curl -sS -X DELETE "$AH/api/instances/$INSTANCE_ID?confirm=true&wait=true" \
  -H "Authorization: Bearer $AH_TOKEN" \
  -o /dev/null -w 'HTTP %{http_code}\n'
```

The expected success status for this waited delete is `204`. Do not retry
against a different instance ID if the original returns `404`; that is the
expected final result for an asynchronous deletion that has completed.
