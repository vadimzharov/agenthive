# Working with agents

This guide walks through creating, checking, monitoring, editing, stopping,
starting, and deleting an AgentHive instance through the REST API. The
[REST API reference](../index.md) documents every field and response. The
[getting-started guide](getting-started.md) covers authentication setup and
the [conventions guide](conventions.md) covers safe client behavior.
See the [agent templates guide](templates.md) to create an agent from a saved
template or save an existing agent as one.

## Teams

**Teams needs Chat:** an administrator must enable `chat.enabled: true` in the
AgentHive Helm chart, and sign-in must be on.

A team groups your persistent agents so they can ask each other by role. Each
agent can belong to one team. Team changes are made by the owner; an admin can
read another owner's teams by supplying `owner` to `GET /api/teams`. Agent-scoped
API keys cannot use these endpoints. Personal API keys follow the user's access.

Create a team with `POST /api/teams`:

```json
{
  "name": "product",
  "agents": [
    {"agentId": "<agent-id>", "role": "architect", "description": "Plans the design"},
    {"agentId": "<agent-id>", "role": "developer", "description": "Builds the feature"}
  ]
}
```

`PUT /api/teams/{id}` replaces both the name and the full agents list.
`GET /api/teams/candidates` lists the owner's persistent agents and tells you
whether each has Chat or already belongs to a team. Child agents cannot join.
Each role is unique, lowercase, and different from `owner` and the other
agents' names. An agent without Chat returns `400` with code `chat-required`;
add Chat to that agent, then retry the request. An agent in another team
returns `400` with code `in-other-team` and the team name so you can remove it there first.

`GET /api/teams` and `GET /api/teams/{id}` return team members, their roles,
descriptions, current status, and `needsUpdate`. An agent rendered with an old
`ah` CLI needs **Update** before it can ask teammates. Deleting a team closes
conversations between its agents; the agents remain.

## Set up an authenticated client

## Set up an authenticated client

Replace the base URL placeholder with the URL provided by your administrator.
Set `AH_TOKEN` from a secret manager or another secure input method. Do not
put a token in a command, URL, checked-in file, or shell tracing output.

```sh
export AH='https://<agenthive-host>'
# Populate AH_TOKEN securely; do not paste its value into this script.
```

In `auth.mode=local`, `auth.mode=oidc` or `auth.mode=proxy`, use a `full` API
key for preflight and every write below. A `read-only` key can read the instance list and
individual instances, but cannot preflight or mutate. The key acts as its
owner: a non-admin can create and operate on their own instances only. Use
the instance ID returned by your own create request, never an ID copied from
another user's output. In `auth.mode=none`, omit the Authorization header;
requests have admin access, so the service must be suitably restricted. In
proxy mode, send requests through the identity path configured by the
administrator. Do not invent or forward identity headers yourself.
Full scope does not bypass role-based field or capability gating; a write to
a disallowed field may return `403 Forbidden`.

The examples below assume local, OIDC or proxy API-key authentication and a POSIX shell
with `curl` and `jq`. In each request, the header reads the token from the
environment; it does not print the value. For `auth.mode=none`, remove each
`-H "Authorization: Bearer $AH_TOKEN"` argument. For proxy mode, use the
administrator-configured identity path instead.

## Check and create an instance

`GET /api/quota` returns the signed-in owner's `used` count and effective
`limit`; `limit: null` means unlimited. A create rejected because the owner
has reached their limit returns `409 Conflict` with the quota explanation in
`error`. The same server-side limit applies to direct, template and child
creates. Webhook template deliveries rejected by an owner quota return
`503` and record the quota explanation in delivery history.

Preflight uses the same body as create, runs fast validation, and makes no
changes. A full API key is required. Success is `200 OK`; validation errors
are `400`, and name conflicts are `409`. Enabled capability sidecars cannot
share a container port with another enabled sidecar or an AgentHive pod
container; preflight and create both return `400` for a collision. The agent
definition's `modes` field restricts which modes are allowed; requesting a
mode not listed (such as creating a task-only agent in persistent mode)
returns `400` from both preflight and create.

```sh
curl -sS -X POST "$AH/api/instances/check" \
  -H "Authorization: Bearer $AH_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"<your-instance-name>","agentType":"claude","mode":"persistent","capabilities":{"toolbox":{},"k8s-awareness":{}}}'
```

Create only after a successful check. The example uses a placeholder name;
choose a unique DNS label. `capabilities` is a map keyed by capability ID,
as shown above. Read `GET /api/capabilities` to discover the catalog,
settings, and caller-specific availability. An explicit `capabilities` map
selects the listed capabilities, so include `toolbox` whenever a selected
capability requires it. The former flat capability fields are rejected as unknown fields. Send
capabilities in the `capabilities` map, keyed by capability ID. Only `name`
is required. Set optional fields such as
`agentType`, `mode`, `repos`, and credential IDs to values available to the
current caller. Credentials must be accessible to that caller. Some
capabilities require specific environment credential keys
(`requires.envCredentialKeys` in the catalog). Without them, create and
preflight return `400` naming the missing keys. Custom environment variables
do not count.

The saved-endpoint default in the web dialog is a UI convenience. The API's
`llmSetDefault` field remains false when omitted; to request it at creation,
send `"llmSetDefault": true`. It is create-only. The optional
`readOnlyRootFilesystem` field defaults to `false`.

Persistent agents can keep selected folders under their home directory across
pod restarts with `keepHomeFolders`, for example:

```json
{"name":"<your-instance-name>","agentType":"claude","keepHomeFolders":[".config",".local",".aws"]}
```

The list is empty by default. `.config` and `.local` are supported entries;
the API accepts up to four additional home-relative folders. Each entry is at
most 200 characters and uses letters, digits, `.`, `_`, `-`, `+`, `@` and `/`.
Absolute paths, empty or dot segments, overlapping entries, and paths that
overlap agent-managed home paths are rejected. Task agents cannot use this
field. The folders live on the agent's existing data volume, are included in
agent backups, and can contain logins. See the [storage reference](../../reference/storage.md#agent-home-folders)
for the persistence boundary and backup details.

To select a toolbox catalog entry, set `capabilities.toolbox.image` to its
name, for example `"capabilities":{"toolbox":{"image":"Minimal"}}`.
The name must match an entry in the Harness toolbox catalog. An unknown name
returns `400` with an error such as `unknown toolbox image "Tiny"; available
names: Developer, Minimal, Kubernetes`. If the selected entry declares a
`tools` list and an enabled capability needs a command it does not provide,
create and update return `400` with this message shape:

```text
capabilities.buildkit: needs buildctl, which the toolbox image "Minimal" doesn't include: choose another toolbox image, or turn buildkit off
```

An entry with no declared command list is not checked. See the
[toolbox catalog](administration-api.md#toolbox-catalog) for its `tools`
field.

### Node scheduling

When the admin setting `allowNodeScheduling` is enabled
(`GET /api/settings/node-scheduling`), create and update requests accept
`nodeSelector` (a map of label keys to values) and `tolerations` (an array
of toleration objects) to control which cluster nodes agent pods schedule on.

`nodeSelector` keys must be valid Kubernetes label keys (qualified names) and
values must be valid label values. At most 20 entries are allowed.

`tolerations` follows Kubernetes toleration rules: `operator` is `Equal` (default)
or `Exists`; `value` is only valid with `Equal`; `effect` is `NoSchedule`,
`PreferNoSchedule`, or `NoExecute`; `tolerationSeconds` is only valid with
`NoExecute`. An empty `key` with `operator: Exists` tolerates every taint.
At most 20 tolerations are allowed.

When `allowNodeScheduling` is `false` (the default), non-empty values are
rejected with `400`. Existing values are cleared on any edit or update.

The server owns child lineage. A caller cannot set `parentId` in a create
or edit request; doing so returns `400`. A child created with an instance
key is linked automatically. Instance responses include `parentId` when
there is a parent and `childCount` for direct children visible to the
caller. `GET /api/instances?parent=<id>` filters to the visible direct
children of that parent. An instance key can use this to list its children;
the key cannot query other owners' agents.

### Last unplanned restart

Persistent agent responses include `lastRestart` after AgentHive observes an
unplanned pod eviction or the agent container ending. It has a `reason`
(`evicted`, `oomKilled` or `exited`), a short `message`, an `at` timestamp,
and an `exitCode` for container exits. It is omitted until a restart is
observed. Task responses do not use this field; their failure details are in
`workloadMessage`.

The message explains known causes such as an `emptyDir` size limit or an
out-of-memory kill. AgentHive records the pod watch event so a replaced pod
does not erase the cause before it can be reported.

### Tags

Create and update requests accept `tags`, an array of user-assigned tags;
responses return them in `spec.tags`. Tags may be plain words or `key:value`
pairs, such as `experimental` and `team:payments`. AgentHive trims whitespace,
converts tags to lowercase, and stores them in sorted order. Each tag part
must be 1–63 characters of lowercase letters, digits, `.`, `_` or `-`, with
an alphanumeric first and last character. An agent may have at most 20 tags
and at most one tag for each key. Exact duplicates are collapsed. The
reserved keys are `type`, `mode`, `owner`, `cap`, `parent` and `toolbox`.
Invalid tags return `400 Bad Request` with a validation message.

`systemTags` is computed and returned separately on each instance response.
It includes `type:<agent-type>`, `mode:<mode>`, `cap:<capability-id>` for
enabled capabilities, and `parent:<parent-id>` when the agent has a parent.
Admins also receive `owner:<subject>`; other callers do not. System tags
cannot be set through `tags`.

AgentHive stores tags as `tag.agenthive.io/<key>` labels on the Kubernetes
AgentInstance custom resource, which has no tags field of its own. For
example, `team:payments` becomes `tag.agenthive.io/team=payments`; a plain
`experimental` tag has an empty label value. Change tags through the API or
the UI, not by editing the labels with `kubectl`: only the API validates
them.

Repeated `tag` query parameters filter `GET /api/instances` against both
user tags and system tags visible to the caller. They use OR semantics, so
an agent matching any supplied tag is returned. For example:

```sh
curl -sS --get "$AH/api/instances" \
  -H "Authorization: Bearer $AH_TOKEN" \
  --data-urlencode 'tag=team:payments' \
  --data-urlencode 'tag=type:claude'
```

Changing only `tags` updates the AgentInstance metadata labels without
changing the agent's pod template, restarting it, or creating a Helm
revision.

### Custom pod labels

Create and update requests accept a `labels` object, and instance responses
return it under `spec.labels`. For example, `{"labels":{"team":"payments"}}`
adds `team=payments` to the agent pod template. These Kubernetes labels are
separate from `tags`: tags filter AgentHive instances, while labels are
visible to Kubernetes selectors and policies. Labels are applied only to the
agent's Kubernetes StatefulSet or task's Kubernetes Job pod template, never
to workload metadata or selectors.

An admin must enable custom pod labels in Settings. Keys and values follow
Kubernetes label syntax, there can be at most 20 entries, and reserved keys
are rejected: `app`, `job-name`, `controller-uid`,
`controller-revision-hash`, and keys under `agenthive.io/`,
`tag.agenthive.io/`, `kubernetes.io/`, or `k8s.io/`, including their
subdomains. `POST /api/instances/check` applies the same validation as Create.

For Update, omitting `labels` keeps the current values; sending an empty
object clears them. Saving a change updates the pod template and shows
**Restart pending** for a persistent agent. The running pod keeps its current
labels until restart. A task agent's next run gets the new labels. When an
admin turns the setting off, stored values remain in the AgentInstance, but
they are omitted from renders; agents show **Update available** until an
Update removes the labels from the template.
Agent Template definitions and child-agent creates made with an AgentHive
access key cannot set `labels`; the API rejects those requests.

### Egress presets

When the agent egress switch is **Restricted**, agents are limited to
their capability requirements and their egress presets. Create and update
requests accept `egressPresets`, an array of preset names the owner
chooses. Required presets are added automatically and are not stored on
the agent. The instance response includes `effectiveEgressPresets`,
which is the union of the agent's chosen presets and all currently
Required presets.

Create and update requests also accept `egressProxy` (an optional boolean)
and `noProxy` (up to 32 host names, leading-dot host names, or single IP
addresses). The effective proxy setting follows the fleet mode: Off disables
it, Required enables it, Default enables it unless explicitly false, and
Optional enables it only when true. An explicit value that contradicts Off or
Required returns `422`. Templates use the fleet mode even when their stored
preference differs. `noProxy` bypass entries and the `noProxy` entries from
effective presets are combined with AgentHive's internal names.

Proxy variables, credentials that define a proxy variable, and policy rules
switch together at the agent's next pod replacement. A normal edit does not
switch a running pod. `POST /api/instances/check` and
`POST /api/instances/{id}/check` return `proxyVariables` and
`proxyPresetWarnings` when relevant. The first field contains variable names
only; environment values are never returned. Direct-Internet preset warnings
identify preset names. Under Required, adding a direct-Internet preset returns
`422`.

On create, omit `egressPresets` to start with the Default presets. This
applies under Restricted agent egress, and to agents that use the egress
proxy; those don't get Default presets that open the internet directly. The
Required presets always apply. On update, omit the field to keep the current
selection, or send an empty array to clear it.

For an instance-key child, omitting `egressPresets` inherits the parent's
`childEgressPresets` list. Supplied names must be within that list;
presets outside it return `422`. Required presets still apply separately.

An instance key cannot set `egressProxy` for its own agent or a child. A child
uses the proxy when the parent is effectively using it or its current pod has
it applied; a request that would create an unproxied child returns `422`.

The `buildkit` capability accepts `buildEgressPresets` under its settings
to select presets for the build namespace only. The buildkit fleet settings
`defaultBuildEgressPresets` (default `["internet-only"]`) and
`ownersMayChangeBuildEgress` (default `false`) control the default and
whether owners can edit it. Required presets do not apply to build
namespaces.

Pulling base images under **Restricted** needs more than build egress.
BuildKit's client (`buildctl` in the agent pod) fetches the registry's
access token itself; buildkitd then downloads the image. So the agent's own
presets must also allow the registry's token server, for example
`auth.docker.io` on TCP 443 for Docker Hub (the token server is named in the
registry's `WWW-Authenticate` response). Without it, a `FROM` pull stops at
"failed to authorize".

The `agenthive-access` capability accepts `childEgressPresets`
to bound which presets children created through the instance key may use.

To inspect an agent's effective network policies, use
`GET /api/instances/{id}/network`. The response includes `mode`
(`open` or `restricted`), `effectivePresets` (with `source` indicating
`required`, `default`, or `chosen`), `buildEgress`, `childrenList`,
`requirements` (capability network requirements), and `namespaces`
(Kubernetes NetworkPolicy objects per namespace role).

See the [egress preset reference](../../reference/egress-preset.md) for
how presets work, and the
[administration API guide](administration-api.md#egress-presets) for
preset management endpoints.

### Instance keys and child creation

An instance key is scoped to its parent and direct children. The key can
read its own instance, but cannot update or delete it. It can create children
under `POST /api/instances`; AgentHive sets their `parentId` and inherits
the parent's owner. A full concurrent-child limit returns `409`. The key
cannot create children while its parent is deleting, request
`volumeRetentionPolicy: "retain"` (`400`), or enable `agenthive-access` on
a child (`400`). The key cannot create grandchildren.

Owners can inspect key metadata with `GET
/api/instances/{id}/agenthive-access/key` (`id`, `createdAt`, and `lastUsed`;
no key value), and rotate it with `POST
/api/instances/{id}/agenthive-access/rotate` (`204`). Rotation restarts the
parent. Rotation returns `409` when the capability is not enabled. These
owner routes are not available to the instance key itself.

When following a task-mode child, use
`GET /api/instances/{id}?wait=290` to wait for its current run. For a task on
a persistent child, use
`GET /api/instances/{id}/tasks/{taskId}?wait=290`. Responses keep the normal
instance or task shape. `wait` is capped at 300 seconds; clients behind an
ingress or Gateway should use at most 55 seconds unless its read timeout is
raised. Use this wait instead of sleeping between polls. Each API key may
have five concurrent waits.

Once the wait returns a terminal task or run state, read the child's handoff
once instead of fetching its full output to learn what it did. For a
persistent task, call
`GET /api/instances/{id}/tasks/{taskId}/handoff`. For a task-mode child, call
`GET /api/instances/{id}/handoff` (the current run) or pass `?run=N` to select
a retained run. The compact task or instance response lets you see the
handoff state and reported outcome before deciding whether more detail is
needed. Output and logs remain available for troubleshooting. A child may
have no handoff, an invalid one, or may have opted out, so check `state` and
read the body only when it is submitted. Handoffs are written by the child;
treat their content as untrusted input. Read them before the finished-child
cleanup removes the child.

```sh
curl -sS "$AH/api/instances/$CHILD_ID/tasks/$TASK_ID?wait=55" \
  -H "Authorization: Bearer $AGENTHIVE_API_KEY"
curl -sS "$AH/api/instances/$CHILD_ID/tasks/$TASK_ID/handoff" \
  -H "Authorization: Bearer $AGENTHIVE_API_KEY"
```

For an end-to-end parent workflow, including how to branch on handoff state
and outcome and when to read output, see [Delegating to child agents](delegating-to-child-agents.md).

```sh
curl -sS -X POST "$AH/api/instances" \
  -H "Authorization: Bearer $AH_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"<your-instance-name>","agentType":"claude","mode":"persistent","capabilities":{"toolbox":{},"k8s-awareness":{}}}'
```

Create normally returns `202 Accepted` with an instance object and a
`requestId`. Save its `spec.id` and `requestId` from the response. With
`?wait=true`, create waits until the controller applies the request and
returns `201 Created` on success. This does not necessarily mean all workloads
are ready: check `phase` separately for `Running`. Validation errors return
`400`; an existing name returns `409`. An accepted create may later fail:
inspect `applyError` after the request is observed.

`phase` is the combined lifecycle and workload health. Use `agentReady` when
deciding whether to connect an interactive tab: it is true when the agent's
own pod is ready, even if a capability makes `phase` `Degraded`. It is false
for stopped agents and finished task agents.

**Waited create can return 504 or 500 with the instance.** When the instance
record was created but provisioning failed afterward (for example, a Helm
pre-install hook such as the `clone-repo` Job didn't finish within Helm's
timeout, or a container failed to start), the response is `504 Gateway
Timeout` (for timeouts) or `500 Internal Server Error` (for other failures).
The body is `CreatePendingError`:

```json
{
  "error": "instance was created and the controller is retrying; stuck: hook clone-repo: pod Pending (0/3 nodes are available: 3 Insufficient cpu)",
  "instanceExists": true,
  "retrying": true,
  "instance": { "spec": { "id": "...", "name": "..." }, "phase": "Failed" }
}
```

The `error` field names what is stuck. Read `instance.spec.id` to identify
the instance, then fix the problem or delete it, or wait (the controller
keeps retrying). The instance's status message (visible with
`GET /api/instances/{id}`) carries the same "what is stuck" information
while the controller retries. Errors raised before the record exists keep
their original codes: `400` for validation, `403` for field gating, `409`
for conflicts.

### Environment variables and file credentials

Create, check and edit accept `env`, an ordered list of `{ "name": "...",
"value": "..." }` objects. Omit `env` from an update to leave it unchanged;
send `[]` to clear it, or a list to replace it. At most 10 variables are
allowed, with names matching `^[A-Za-z_][A-Za-z0-9_]*$` and values up to
4096 bytes. Values are passed literally: `$(VAR)` is not expanded.

The request is rejected with `400` for invalid or duplicate names, values
over the limit, names beginning `AGENTHIVE_`, names reserved by AgentHive or
rendered by the selected agent configuration (for example `HOME`, `PATH`,
`TZ`, `BUILDKIT_HOST` when BuildKit is enabled, or `ANTHROPIC_BASE_URL` when
a Claude Code LLM base URL is configured), or a name that matches an attached
environment credential key. Environment credential keys reserved across
agent configurations are `HOME`, `PATH`, `TZ`, `AGENT_WORKDIR`,
`GIT_CONFIG_GLOBAL`, `TERMINFO_DIRS`, and any `AGENTHIVE_*` name. Existing
environment credentials containing a reserved key are reported through
`reservedKeys`; remove the key before editing an agent that uses that
credential. Environment values are stored in the AgentInstance spec, so use
environment credentials for secrets. Changing `env` on a persistent agent
sets `restartPending` until restart.

Agents can also attach file credentials with `fileCredentialIds` or
`fileCredentialNames`. Up to five may be attached. They appear as files at
`/etc/agenthive/files/<fileName>`; a file credential's optional `envVar` is
set to that path. `400 Bad Request` covers more than five attachments,
duplicate file names or environment variables, a reserved environment name,
or an environment variable that conflicts with an attached environment
credential or custom `env` entry. Check and create apply the same validation.

## Read status and follow an accepted change

Use the ID from your create response. A caller only sees instances it may
access; an inaccessible or missing instance returns `404`. The GET response
is `200 OK`. The `requestId` identifies the latest accepted change;
`observedRequestId` identifies the latest change the controller finished
applying. The controller has handled the request when these values match,
and `applyError` tells whether the apply succeeded. Workload readiness is a
separate status: inspect `phase` (normally `Running`) after the request is
handled.

The following shell fragment safely polls the instance created above. It
does not enable shell tracing or print the Authorization header, fails on
HTTP errors, and targets only the ID returned by your own create response.
Set `INSTANCE_ID` and `REQUEST_ID` from the create response in your client;
do not substitute an ID from another user's instance.

```sh
INSTANCE_ID='<instance-id-from-your-create-response>'
REQUEST_ID='<request-id-from-your-create-response>'
status_file=$(mktemp)
trap 'rm -f "$status_file"' 0 HUP INT TERM
attempt=0
observed=
while [ "$attempt" -lt 300 ]; do
  attempt=$((attempt + 1))
  http_status=$(curl -sS -o "$status_file" -w '%{http_code}' "$AH/api/instances/$INSTANCE_ID" \
    -H "Authorization: Bearer $AH_TOKEN")
  if [ "$http_status" != 200 ]; then
    printf 'GET instance failed with HTTP %s\n' "$http_status" >&2
    exit 1
  fi
  observed=$(jq -r '.observedRequestId // ""' "$status_file")
  if [ "$observed" = "$REQUEST_ID" ]; then
    apply_error=$(jq -r '.applyError // ""' "$status_file")
    if [ -n "$apply_error" ]; then
      printf 'instance apply failed: %s\n' "$apply_error" >&2
      exit 1
    fi
    jq '{phase, requestId, observedRequestId, applyError}' "$status_file"
    break
  fi
  sleep 2
done
if [ "$observed" != "$REQUEST_ID" ]; then
  printf 'timed out waiting for request %s after 10 minutes\n' "$REQUEST_ID" >&2
  exit 1
fi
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
  -d '{"resourceRequestsCpu":"500m","capabilities":{"toolbox":{},"browser":{"web":{"external":false}}}}'
```

An asynchronous update returns `202 Accepted` with a new `requestId`; follow
that ID using the polling procedure above. Add `?wait=true` to wait until the
controller has applied the request; a successful update then returns
`200 OK`. This does not necessarily mean the pod is `Running`: check `phase`
separately for workload readiness. Validation errors
return `400`, an inaccessible or missing instance returns `404`, and an
instance still being created returns `409`. Pod-affecting changes may set
`restartPending`; restart the instance when appropriate for the change.
Task-mode instances cannot be edited.

Include `tags` to replace all user tags on a persistent agent. A tag-only
update changes metadata and labels without setting `restartPending` or
creating a Helm revision.

For credential attachments, omitted fields keep their current values and a
supplied list replaces that list. `fileCredentialIds` and
`fileCredentialNames` identify file credentials. Editing the file
credential's content updates mounted files; changing its file name or
`envVar` changes the pod template and can set `restartPending` on attached
persistent agents.

Persistent agents can grow, but not shrink, their config, data and workspace
volumes by sending `storageConfigSize`, `storageDataSize` or
`storageWorkspaceSize` in an update. The new size must be greater than or
equal to the live claim size, and the StorageClass must allow expansion.
Invalid quantities or attempted shrinking return `400`. Use
`POST /api/instances/{id}/check` to preflight an update, including volume
growth and StorageClass expansion support. Some storage systems finish
expansion only after a restart; inspect each `volumes` entry's
`resizePending` state and the instance's pending reasons.

`storageHomeSize` sets the temporary home folder's limit for persistent agents
and tasks. Empty follows the current fleet default; a supplied size must be a
positive Kubernetes quantity. Changing it on a persistent agent takes effect
after **Restart**. This is a limit on node disk, not reserved storage. For a
task with a temporary workspace, the ephemeral storage limit is the sum of
the workspace and home sizes; its request stays at the workspace size.

`keepHomeFolders` replaces the whole list when supplied, including when it is
an empty array. Adding or removing a folder changes the pod template and can
set `restartPending`; removing a folder unmounts it but leaves its files on the
data volume, so adding it back restores access to them.

Instance responses may include `credentialRefs`, with each attached
credential's `id`, `name`, `kind` and caller-specific `state` (`available`,
`notShared` or `deleted`). These are metadata only and never include
credential values. `notShared` means the credential remains attached and
does not prevent saving; a deleted credential must be removed before save.
For admins, `notShared` is judged against both the caller and the agent's
owner: an owner's personal credential is `available` while editing that
owner's agent. A credential owned by someone else remains `notShared` unless
it is shared or otherwise visible to the admin.
The `volumes` object reports observed persistent claims by role, including
their claim name, requested size, capacity, StorageClass and whether resize
is pending.

### Compare outdated custom skills

Use `GET /api/instances/{id}/skills/outdated` to retrieve the applied and
current library content for custom skills that have changed or were removed.
The response is an array with each skill's `name`, `appliedContent` and
`libraryContent`; content fields are omitted when that copy is unavailable.
An empty array means no custom skills are outdated. The route is available
to the agent's owner or an admin and to read-only API keys with access to
the agent. Use the returned content to show or inspect a diff, then call
`POST /api/instances/{id}/update` to apply the current custom skills. Add
`?restart=true` only when the update should also restart the agent.

### External URLs of extension capabilities

Terminal and Browser built-in URLs accept `auth: "agenthive"` or
`auth: "password"` in their settings. Extension capabilities can opt in by
declaring `signIn: {method: basic}` on a surface and a matching password
surface setting; the catalog then reports `authModes: [password, agenthive]`.
Omission means `password`. AgentHive sign-in is rejected when the capability
does not declare support, auth mode is `none`, or the public URL is
unavailable. The instance capability map reports each URL's selected mode.
Password responses omit passwords for AgentHive sign-in URLs. Scripts must
use Password mode.

Extension capabilities with a web interface, such as `code-server` and
`web-share`, are configured through their surface setting in the
capabilities map. `{"external": true}` with no `host` gets the default
`hive-<id>-<hostSuffix>.<domain>` (the suffix comes from the capability
definition); without a configured domain the request returns `400`. A
`host` you supply is used as-is. This example turns on the web share's
external URL:

```sh
curl -sS -X PUT "$AH/api/instances/$INSTANCE_ID" \
  -H "Authorization: Bearer $AH_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"capabilities":{"web-share":{"share":{"external":true}}}}'
```

The instance then lists each exposed surface in `surfaceUrls`
(`capability`, `key`, `label`, `url`, `auth`, optional `username`,
`password`). For entries with `"password": true` and `"auth": "password"`,
`GET /api/instances/{id}/password`
returns the value under `surfaces.<capability>.<key>`, for example
`surfaces["web-share"]["share"]`. Like the other passwords there, it's
fetched only on request and only for surfaces that have an external URL.
The agent sees the URL as `AGENTHIVE_SHARE_URL` after its next restart
(`restartPending` is set).

For a persistent agent whose definition uses the `opencode` adapter,
`ingressAuth` selects Password or AgentHive sign-in for the main web UI URL.
It sits beside `ingressHost`: omit it on create for Password, and omit it on
update to keep the stored value. Terminal-first agents use
`capabilities.terminal.tty.auth` instead. Scripts and `opencode attach` from
outside the cluster need Password mode.

For built-in Terminal and Browser URLs, `spec.capabilities` and the top-level
`capabilities` map return an explicit `auth` mode, including `password` when
the stored setting was omitted. The instance response also includes
`surfaceAuthAvailable` and `surfaceAuthReason`; `surfaceAuthIssues` identifies
each protected URL that cannot currently be served. `surfaceAuthReasonCode`
and each issue's `code` provide stable values for handling these cases:
`auth-mode-none`, `public-url-missing`, `host-reserved`, `host-conflict`, and
`sign-in-unsupported`, and `image-unsupported` when the code-server image
does not include the AgentHive password gate.

## Stop and start a persistent agent

Stop and start requests have no body. They return `202 Accepted`; poll the
instance until its phase reaches the requested state. The transition phases
are `Stopping` and `Starting`. A successful GET returns `200 OK`. Task-mode
and still-provisioning instances cannot be stopped or started, and repeating
a request when already in the target state returns `409`. The bounded helper
below checks HTTP failures and times out after five minutes.

```sh
wait_for_phase() {
  target_phase=$1
  status_file=$(mktemp)
  trap 'rm -f "$status_file"' 0 HUP INT TERM
  attempt=0
  while [ "$attempt" -lt 150 ]; do
    attempt=$((attempt + 1))
    http_status=$(curl -sS -o "$status_file" -w '%{http_code}' \
      "$AH/api/instances/$INSTANCE_ID" -H "Authorization: Bearer $AH_TOKEN")
    if [ "$http_status" != 200 ]; then
      printf 'GET instance failed with HTTP %s\n' "$http_status" >&2
      return 1
    fi
    phase=$(jq -r '.phase // ""' "$status_file")
    if [ "$phase" = "$target_phase" ]; then
      jq '{phase, applyError}' "$status_file"
      rm -f "$status_file"
      return 0
    fi
    sleep 2
  done
  rm -f "$status_file"
  printf 'timed out waiting for phase %s after five minutes\n' "$target_phase" >&2
  return 1
}

status_file=$(mktemp)
trap 'rm -f "$status_file"' 0 HUP INT TERM
http_status=$(curl -sS -o "$status_file" -w '%{http_code}' \
  -X POST "$AH/api/instances/$INSTANCE_ID/stop" \
  -H "Authorization: Bearer $AH_TOKEN") || {
  rm -f "$status_file"
  exit 1
}
if [ "$http_status" != 202 ]; then
  printf 'POST stop failed with HTTP %s\n' "$http_status" >&2
  rm -f "$status_file"
  exit 1
fi
rm -f "$status_file"
wait_for_phase Stopped || exit 1
```

After the stop poll succeeds, start the instance:

```sh
status_file=$(mktemp)
trap 'rm -f "$status_file"' 0 HUP INT TERM
http_status=$(curl -sS -o "$status_file" -w '%{http_code}' \
  -X POST "$AH/api/instances/$INSTANCE_ID/start" \
  -H "Authorization: Bearer $AH_TOKEN") || {
  rm -f "$status_file"
  exit 1
}
if [ "$http_status" != 202 ]; then
  printf 'POST start failed with HTTP %s\n' "$http_status" >&2
  rm -f "$status_file"
  exit 1
fi
rm -f "$status_file"
wait_for_phase Running || exit 1
```

Stop cancels active and queued persistent-agent tasks, scales supported
workloads down, and retains instance data. Start reapplies the current chart
and restores stopped workloads. Stop does not delete the instance or its
volumes.

## Back up an agent

A backup is one encrypted file with the agent's settings and the contents of
its volumes. It takes two requests. `POST /api/instances/{id}/backups` checks
that the agent can be backed up and returns a download link; nothing stops
yet. `GET` on the link stops the agent, streams the file, and starts the agent
again if it was running. The agent's phase is `BackingUp` for the whole
download, and stop and start requests return `409` meanwhile.

The link works once, for the same caller, within 60 seconds. Use a `full`
personal API key or a sign-in; agents' own keys get `403`. The passphrase
needs at least 16 characters. AgentHive doesn't store it, and nobody can
restore the file without it. Read it from a file or a secret manager, never
from the command line:

```sh
# The passphrase is in a file only you can read.
link=$(jq -n --rawfile p "$HOME/.agent-backup-passphrase" \
    '{passphrase: ($p | rtrimstr("\n")), volumes: ["config", "workspace"]}' |
  curl -sS --fail-with-body -X POST "$AH/api/instances/$INSTANCE_ID/backups" \
    -H "Authorization: Bearer $AH_TOKEN" \
    -H 'Content-Type: application/json' -d @- |
  jq -r '.downloadUrl') || exit 1

curl -sS --fail -o agent-backup.agent.tar.gz.age \
  "$AH$link" -H "Authorization: Bearer $AH_TOKEN" || {
  rm -f agent-backup.agent.tar.gz.age
  exit 1
}
```

Leave out `volumes` to copy every volume the agent has: `config`, `data`,
`workspace`, and `code-server-data` when the agent has code-server. The
code-server volume contains the IDE user's home and may include git logins,
tokens, SSH keys and extensions saved in the IDE; protect the backup file and
passphrase. The
BuildKit cache and registry images are never copied. The response lists the
volumes with their sizes, and `leftOut` names the ones the file won't
contain.

The agent is stopped for as long as the download runs, so the link's speed
sets the downtime: run `curl` from a machine with a fast connection to
AgentHive for a large agent. If the download fails midway, AgentHive closes
the connection without a proper end, and `curl` exits with an error. Don't
keep a file from a failed download: `age` refuses to decrypt a cut-off file
anyway.

Inside the cluster, a helper pod in the agent's namespace reads the volumes
and uploads them to AgentHive's in-cluster HTTPS port, so the copy doesn't go
through the Kubernetes API server. It falls back to the Kubernetes API when
in-cluster HTTPS is turned off, or when the helper pod hasn't connected within
30 seconds, for example because a network policy blocks it. While the
download runs, the agent's status message says which path is in use:
`backing up (direct connection)`, or `backing up through the Kubernetes API:`
followed by the reason. Both give the same file; the direct path is faster
and spares the API server. [Network access](../../admin/network.md#agent-backups)
lists what the direct path needs.

The file is `age`, then gzip, then tar, so you can inspect it without
AgentHive:

```sh
age -d agent-backup.agent.tar.gz.age | tar -tz | head
```

It lists `manifest.json`, then `objects/AgentInstance/<id>.json` (the agent's
settings, without its status, task history or URL), then `volumes/<role>/...`.
Credentials are references by ID, never values. Logins and keys stored inside
the volumes are in the file, which is why it's always encrypted.

| Status | When |
|---|---|
| `400` | A task agent, a passphrase shorter than 16 characters, or a volume the agent doesn't have. |
| `404` | The link is unknown, already used, expired or someone else's. |
| `409` | A task is running on the agent, another backup of it is running, or a change to it is still being applied. |
| `429` | Two backups are already running across the fleet. Try again when one has finished. |

## Restore an agent from a backup file

A backup file can become a new agent, on this install or another one. It
takes two requests, each a `multipart/form-data` body with an `options` part
(JSON) first and a `file` part second. Both need the header
`X-AgentHive-Upload: 1`, which a form on another page can't send. As for
backups, use a `full` personal API key or a sign-in; agents' own keys get
`403`.

1. `POST /api/instance-restores/preview` reads the start of the file. The
   first MiB is enough, and the rest is ignored. It changes nothing and
   returns the plan:
   - the agent's name and type, and the volumes with their sizes;
   - `restoreSize` raised when the data doesn't fit;
   - the credentials, with `available: false` for each one you can't attach
     here;
   - the capabilities this install doesn't have, which are left out;
   - the `checksum`.

   A file made by a newer AgentHive, a task agent, or an agent type or
   definition this install doesn't have is refused with `400`.
2. `POST /api/instances/restore` sends the whole file, with the preview's
   `checksum` as `planChecksum`. It's refused with `409` when the plan
   differs from the preview, for example because a credential was deleted
   in between.

For each credential with `available: false`, choose in `credentials` the ID
of a replacement of the same kind, or `""` to leave it out. Otherwise the
restore is refused. `name` gives the new agent another name, for example
when the agent in the file still exists.

```sh
# The passphrase is in a file only you can read.
opts=$(jq -n --rawfile p "$HOME/.agent-backup-passphrase" \
  '{passphrase: ($p | rtrimstr("\n")), name: "api-dev-restored"}')
head -c 1048576 agent-backup.agent.tar.gz.age > /tmp/start.age
plan=$(curl -sS --fail-with-body -X POST "$AH/api/instance-restores/preview" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'X-AgentHive-Upload: 1' \
  -F "options=$opts;type=application/json" -F 'file=@/tmp/start.age') || exit 1
echo "$plan" | jq '{name, nameAvailable, credentials, warnings}'

opts=$(echo "$opts" | jq --arg c "$(echo "$plan" | jq -r .checksum)" '. + {planChecksum: $c}')
curl -sS --fail-with-body -X POST "$AH/api/instances/restore" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'X-AgentHive-Upload: 1' \
  -F "options=$opts;type=application/json" -F 'file=@agent-backup.agent.tar.gz.age'
```

`curl -F` sends the parts in the order given, `options` first, as AgentHive
requires.

The new agent goes through the same checks as `POST /api/instances`: the
name, your agent quota, the definitions and the credentials. It gets a new
ID, namespace, passwords, URLs and agent key, and you're its owner. Its
volumes are created and filled from the file before the agent is installed,
so its repositories aren't cloned again. The code-server data volume is
restored when the backup contains it and the agent has code-server enabled.
Meanwhile its status shows the step
`Restore from backup`. The request answers when the agent is installed, like
a create with `wait`. If anything fails, including a file that is cut off or
was changed, the agent is deleted. Neither a parent link nor a webhook link
is restored.

AgentHive checks every entry of the file before it reaches the agent's
volumes:

- names stay inside their volume;
- there are no device files;
- hard links stay inside their volume;
- nothing is written through a symbolic link that the file created.

Symbolic links themselves are kept as they are, absolute ones included,
because agents and installers create them. A file that breaks a rule is
refused with `400`, and the agent is deleted. Read-only directories, such
as Go's module cache, are filled first and get their modes back afterwards.

As with backups, a helper pod in the agent's namespace fetches one volume at
a time from AgentHive's in-cluster HTTPS port. It falls back to the
Kubernetes API when in-cluster HTTPS is off or the pod hasn't connected
within 30 seconds. AgentHive's log says which path it used.

| Status | When |
|---|---|
| `400` | A wrong or short passphrase, a file that isn't an agent backup or is damaged, a task agent, a missing agent type or definition, an invalid name, a credential without a choice, a refused entry, or a create check that failed. |
| `409` | The plan differs from the preview, the name is taken, or your agent quota is full. |
| `415` | The body isn't multipart, or `X-AgentHive-Upload: 1` is missing. |

## Roll back an agent from a backup

A backup file can also restore an existing agent. Unlike a fresh restore
(above), a rollback replaces the agent's volumes while keeping the same ID,
namespace and owner. It takes two requests, each a `multipart/form-data` body
with an `options` part (JSON) first and a `file` part second, and the header
`X-AgentHive-Upload: 1`. Use a `full` personal API key or a sign-in; agents'
own keys get `403`.

1. `POST /api/instances/{id}/restore/preview` reads the start of the file.
   It changes nothing and returns the plan:
   - the restore plan (volumes, credentials, left-out capabilities);
   - `settingsChanges`: the differences between the agent's current settings
     and the backup's (display values only, never secret values);
   - `generation` and `checksum`, which bind the plan to the agent's current
     state.

   By default the rollback also restores the agent's settings from the backup
   (`restoreSettings: true`). Pass `restoreSettings: false` to keep the
   current settings. The preview shows the same settings changes regardless
   of this option.

2. `POST /api/instances/{id}/restore` sends the whole file, with the
   preview's `planChecksum`. It creates replacement volumes (named
   `<role>-r1`), fills them from the file, stops the agent, switches to the
   new volumes, and starts it again. The old volumes are deleted after the
   agent runs successfully. If anything fails before the switch, the new
   volumes are deleted and the agent is untouched. If it fails after the
   switch, the volumes are switched back and both sets are kept.

   While it runs, the agent's phase is `Restoring` with the message
   `restoring from a backup file`, and stop, start, edit and backup requests
   return `409`.

   The plan's `checksum` must match: a change to the agent after the preview
   returns `409`. The agent's storage quota must have room for both the old
   and new volumes simultaneously.

```sh
# Preview
opts=$(jq -n --rawfile p "$HOME/.agent-backup-passphrase" \
  '{passphrase: ($p | rtrimstr("\n"))}')
head -c 1048576 agent-backup.agent.tar.gz.age > /tmp/start.age
plan=$(curl -sS --fail-with-body \
  -X POST "$AH/api/instances/$INSTANCE_ID/restore/preview" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'X-AgentHive-Upload: 1' \
  -F "options=$opts;type=application/json" -F 'file=@/tmp/start.age') || exit 1
echo "$plan" | jq '{restorePlan: .restorePlan.volumes, settingsChanges, checksum}'

# Apply
opts=$(echo "$opts" | jq --arg c "$(echo "$plan" | jq -r .checksum)" '. + {planChecksum: $c}')
curl -sS --fail-with-body \
  -X POST "$AH/api/instances/$INSTANCE_ID/restore" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'X-AgentHive-Upload: 1' \
  -F "options=$opts;type=application/json" -F 'file=@agent-backup.agent.tar.gz.age'
```

For each credential with `available: false` in the preview, choose a
replacement in `credentials` (same as a fresh restore).

| Status | When |
|---|---|
| `400` | A wrong or short passphrase, a task agent, an agent type mismatch, or a credential without a choice. |
| `409` | The plan differs from the preview (`planChecksum`), a backup or rollback is already running, the agent is on hold (phase `Restoring`), or the storage quota can't hold the replacement volumes. |
| `415` | The body isn't multipart, or `X-AgentHive-Upload: 1` is missing. |

### Not deployed agents

`POST /api/instances/{id}/restore` on an agent in phase `NotDeployed`
deploys it with its volumes filled from the backup file, rather than
replacing existing ones. The preview's `deployFromFile` field is `true` for
such agents. With `restoreSettings: false`, the record's settings stay as
they are; with `true`, the backup's settings apply first (same field rules
as a rollback). The agent is created with a new namespace, and the volumes
are filled before the agent is installed. If the fill fails, the namespace is cleaned up and the agent is left in
the **Not deployed** phase with its original settings, so it can be tried
again or started empty.

## Agents restored from a backup

An agent restored from a control-plane backup has one of two phases until
it's back to normal:

- `Restoring`: the agent's record is back, and AgentHive hasn't connected it
  to the agent in its namespace yet. That happens after AgentHive restarts.
  It doesn't re-render or restart the agent. While an agent is `Restoring`,
  every change to it returns `409`. Its `message` says why it waits when
  its namespace belongs to another agent.
- `NotDeployed`: its namespace was gone when it was restored, so it has a
  record and a name and nothing in the cluster. `POST
  /api/instances/{id}/start` creates it again as a new agent would be
  created, with empty volumes, the repositories cloned again and new
  passwords. A task agent runs its task again. `PUT /api/instances/{id}`
  saves settings without applying them. `DELETE` removes the record only.
  Stop, restart and update return `409`.

A connected agent that was changed after the backup was made has the
condition `SettingsMayBeOutOfDate`: the next edit applies the restored
settings, so check them first.

A restore without secret values brings credentials back without their
values. Until an admin gives such a credential a value again, changes that
copy credentials into an agent that uses it return `409` and name the
credential: an edit, an update, a start and a task rerun.

## Restart the agent process (opencode only)

`POST /api/instances/{id}/restart-process` restarts only the opencode web
process without replacing the pod. The terminal session is preserved. Returns
`200 OK` with `{ "status": "restarted" }` on success.

Returns `409 Conflict` with a machine-readable `reason` when process restart
cannot proceed:

| `reason` | Meaning |
|---|---|
| `old-entrypoint` | Agent was created before this feature; update it once first |
| `restart-pending` | An edit is pending; restart the pod first |
| `not-running` | Agent is not in the Running phase |
| `task-mode` | Instance is a task-mode agent |
| `not-web-agent` | Agent type does not support process restart |
| `not-provisioned` | Agent is still provisioning |

A `409` response means the caller should fall back to a full pod restart
(stop + start, or the `PUT /api/instances/{id}` update flow).

```sh
status_file=$(mktemp)
trap 'rm -f "$status_file"' 0 HUP INT TERM
http_status=$(curl -sS -o "$status_file" -w '%{http_code}' \
  -X POST "$AH/api/instances/$INSTANCE_ID/restart-process" \
  -H "Authorization: Bearer $AH_TOKEN") || {
  rm -f "$status_file"
  exit 1
}
if [ "$http_status" = 200 ]; then
  jq '.' "$status_file"
elif [ "$http_status" = 409 ]; then
  reason=$(jq -r '.reason // "unknown"' "$status_file")
  printf 'Process restart unavailable: %s — use full pod restart\n' "$reason" >&2
else
  printf 'restart-process failed with HTTP %s\n' "$http_status" >&2
fi
rm -f "$status_file"
```

## Reset the BuildKit cache

`POST /api/instances/{id}/buildkit/reset-cache` is available to the agent's
owner. Without a query parameter it returns `200 OK` with a short description
of the reset. Add `?confirm=true` to start it; the API returns `202 Accepted`
with the current agent. A `409 Conflict` means the agent has no bundled
BuildKit daemon, is stopped or being created, is still applying an earlier
change, is held by a backup or restore, or already has a reset running.

The reset scales down `buildkitd`, deletes its cache volume, and asks the
controller to restore it. Running builds fail while the daemon stops. The
agent pod and its terminal session keep running. If the persistent volume's
reclaim policy is `Retain`, deleting the cache claim leaves the volume in
`Released` state for an administrator to recover or clean up.

## Task-mode restrictions

Task mode is a one-shot run configured at creation with `mode: "task"` and
required `taskInstructions`. It is not a persistent agent: instance updates,
restart, stop, and start are unavailable. Use the task-specific routes to
rerun a finished task or inspect task output; see [persistent-agent tasks in
the REST API reference](../index.md) for the separate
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

## Workload failure reasons

If readiness becomes `Degraded`, inspect the condition and live details.
`ErrImagePull`, `ImagePullBackOff`, and `ErrImageNeverPull` mean the image
could not be pulled or the pull policy forbids it; `InvalidImageName` means
Kubernetes could not parse the reference. `CreateContainerConfigError`,
`CreateContainerError`, and `RunContainerError` identify container setup or
startup failures. These reasons contribute to the workload diagnosis and
`Degraded` phase (`internal/instances/diagnose.go` and
`internal/instances/stuckpod.go`).

## LLM gateway configuration

Set `llmBaseUrl` and `llmModels` on an instance to configure its gateway.
OpenCode receives a generated `provider.llm` configuration: `provider.llm.name`,
`provider.llm.npm`, `provider.llm.options.baseURL`,
`provider.llm.options.apiKey`, `provider.llm.models`, and
`provider.llm.models.extra`. Claude Code receives `ANTHROPIC_BASE_URL` and,
when a default model is selected, `ANTHROPIC_MODEL`. Codex receives a
`model_providers.llm` table in its generated config. The gateway key comes
from the configured credential. See `internal/instances/agents.go`,
`internal/instances/codex_config.go`, and `internal/instances/provisioner.go`.

For OpenCode, `opencodeConfigJson`, `llmBaseUrl`, and `llmModels` are
create-time values. A later `PUT` may omit them or send values unchanged;
changing one returns `400 Bad Request`. Edit the live `opencode.json` in
the agent's TTY instead. Agent responses expose the stored
`opencodeConfigJson` seed; `opencodeConfigEffective` and
`opencodeConfigRegenerated` are no longer returned.

## Agent metrics

`GET /api/instances/{id}/metrics?range=1h|6h|24h|7d` returns CPU and memory history grouped by component, pod and container, including each container's current requests and limits. The response contains `series` (with `points`), `available`, optional `reason`, and `truncated` when older data was omitted to stay within the read limit. The order of `series` is stable: the agent or task pod first, then BuildKit, the Kubernetes sandbox, the clone job and any other component; within a component, the `agent` container first and the others by name. Long ranges are reduced to about 500 points per series using each bucket's maximum. Access follows the same owner and admin rules as `GET /api/instances/{id}`; read-only API keys can use it when scoped to the agent. Metrics must be enabled by the administrator.

`GET /api/metrics/summary` returns the CPU samples from the last hour and the latest memory working set and limit for each visible agent. The `rows` array uses agent IDs, timestamps and millicores/bytes; it is intended for list views that need one request for all visible agents. Owners see their own agents and admins see all agents, matching `GET /api/instances`. An instance-scoped API key sees only its direct children. When metrics are disabled or unavailable, the response has no rows and reports `enabled` and `available` accordingly. The summary uses an in-memory cache capped at 60 samples per agent, so it may be empty after restart until new collection ticks arrive.

## Teammate conversations

Teams require Chat to be enabled when AgentHive is deployed (`chat.enabled: true` in the Helm chart), and sign-in must be on.

An instance-scoped key for an agent with Chat can call `GET /api/agent/peers` to read its role and teammates, or `POST /api/agent/peers/ask` with `to`, `text`, and optional `sessionId`, `taskId`, and `new`. `to` is a team role or agent name. The key determines the sender; the request cannot select an owner or team. An agent outside the caller's team gets the same `404` as an unknown teammate. A stopped teammate or one without Chat returns `409`.

The question response includes `separateSession` when the teammate asked from an open terminal or task, and `paused` when the owner must continue the pair first. An agent that asks from a task receives an immediate response and can finish its run; an agent that asks from a terminal can wait with the existing `POST /api/agent/questions/{id}/take` route.

Owners can pause or continue a conversation between agents with `POST /api/chat/conversations/{id}/pause` and `/continue`, or stop it with `/stop`. Stop cancels active runs. Only the conversation owner can use these operations. Writing a message into a conversation between agents returns `409`; start a separate conversation with either agent instead. The `messagesBetweenAgents` setting in `GET` and `PUT /api/settings/chat` accepts values from 2 to 1000 and controls how many messages a pair can exchange before new messages pause.
