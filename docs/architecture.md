# Architecture

## Agent metrics

When enabled, an in-process collector discovers metrics-server and lists cluster PodMetrics once per interval, then attributes pods to agents and groups container samples by component. Kubernetes sandbox pods are summed into one per-agent component and use their namespace ResourceQuota as the limit. It appends daily JSON-lines records under a dedicated PVC; the last hour is also kept in memory. A cleanup pass waits for the live-state cache, then runs at startup and every ten minutes to remove deleted-agent directories and files older than seven days. If metrics-server is unavailable, collection pauses and reports the reason while cleanup continues. The feature is disabled by default; enabling it adds metrics.k8s.io pod read permissions and a separate PVC.

## Agent definition catalog

### Sandbox permission sets

Administrators store named sandbox permission sets as JSON in an AgentHive
namespace ConfigMap. When an agent attaches a set, apply creates the
`agenthive-sandbox-rbac` RoleBinding in that sandbox first, then reconciles a
namespace-scoped Role and RoleBinding for each selected set. Apply removes
managed set objects when sets are detached; editing a set fans out reconciliation
to each attached agent without a Helm upgrade or pod restart.

Built-in agent definitions are stored as validated Kubernetes custom
resources. The signed-in `GET /api/agent-definitions` catalog exposes only
valid entries and safe metadata; it never returns templates, setup scripts,
or file contents. Instance type validation remains limited to opencode,
Claude Code, and Codex during this phase. The chart readiness probe uses
`/readyz`; `/healthz` remains the liveness endpoint.

## Agent templates

Agent templates are namespaced `AgentTemplate` custom resources stored in
AgentHive's namespace. Each record stores a create request without the
agent name, a small list of permitted parameters, owner and sharing
metadata, and update stamps. Names are unique per owner through atomic
name claims. A template is a snapshot for future creation; changing it
does not alter existing agents. Deployment from a template is implemented
separately.

How AgentHive works inside, and why it is built the way it is. Most sections
also record how a feature was verified and which bugs live testing caught,
because those notes explain constraints that are easy to break again.

For a short overview, see the [README](../README.md#how-it-works). For the operator/API-client flow to update and restart individual agents, see [Agent lifecycle](concepts/agent-lifecycle.md).

## Contents

- [Overview](#overview)
- [Design principles](#design-principles)
- [Multi-user: identity, ownership, isolation](#multi-user-identity-ownership-isolation)
- [AgentHive access and child agents](#agenthive-access-and-child-agents)
- [Agent types and images](#agent-types-and-images)
- [Task mode](#task-mode)
- [Capabilities](#capabilities)
- [Workspace, repositories and saved configs](#workspace-repositories-and-saved-configs)
- [LLM providers](#llm-providers)
- [Networking and access](#networking-and-access)
- [Storage and runtime](#storage-and-runtime)

## Overview

```
                 ┌──────────────────────────────┐
  admin  ──────► │  agenthive (1 pod)            │
  (UI/API)       │  web/ + REST API              │
                 │  internal/instances:          │
                 │   - Store (AgentInstance CRs) │
                 │   - AgentInstance controller  │
                 │   - agentrun controller       │
                 └──────────────┬───────────────┘
                                │ client-go          │ Helm SDK
                                ▼                     ▼
                 namespace per instance     helm release per instance
                 (quotas, NetworkPolicy,    (charts/agenthive-instance,
                  ssh/env Secrets)           embedded in the binary)
```

AgentHive is one Go binary (`cmd/agenthive`) that serves the admin UI and a
REST API, and runs controllers. Each instance is an `AgentInstance` custom
resource in AgentHive's namespace (named by the instance's ID). It becomes
its own namespace, `hive-<id>`, plus one Helm release of
`charts/agenthive-instance` in it (see
[Instance identity](#instance-identity-name-id-and-namespace)). The API
validates a change and saves it to the CR; the controller applies it and
reports back in the CR's status (see
[The AgentInstance controller](#the-agentinstance-controller)). Other
AgentHive state lives in ConfigMaps and Secrets in its namespace, plus a
PVC for saved configs. Image recipes live in a ConfigMap; each requested
image build runs as a Kubernetes Job in the AgentHive-owned `agenthive-builds`
namespace. Each Job uses the rootless variant of the fleet-configured BuildKit
image, runs `rootlesskit buildkitd` and `buildctl` in one container, and mounts
the subordinate ID maps used by pod user namespaces. Build history outlives
each Job, while the per-build registry credential and Dockerfile objects are
removed when execution ends. The design behind the CRD and the controller is
in [design/operator.md](design/operator.md).

### Admin UI routing

The admin UI is a single-page application (SPA) built to `web/dist` and
served by the Go binary at `/`. The backend serves `index.html` only for a
path that is **not under `/api/` and has no `.` in its last segment**
(e.g. `/agents`, `/agents/<id>/terminal`); this allows the frontend to use
clean path-based URLs instead of hash fragments. Any other unmatched path — a
missing API path, `/favicon.ico`, etc. — gets a `404` with
`Cache-Control: no-store`. The browser Back/Forward buttons work correctly,
and deep links (copied URLs, bookmarks, page reloads) open the right page.
The root path `/` redirects to `/agents`. Unknown paths are replaced with
`/agents`. An unknown agent ID is replaced with `/agents` and shows
"Agent not found". An unknown tab for an agent is replaced with the default
tab (Terminal for persistent agents, Output for tasks). Task instances that
finish while you're on TTY, Bash or Browser are redirected to Output. The
Status tab stays reachable for finished tasks.

### History

This is the multi-tenant control plane sitting on top of what was
previously a single, hand-`helm install`ed opencode deployment (see
`opencode-docker` (a separate repository)'s `helm/` chart, which
`charts/agenthive-instance` here started as a copy of). Changes to the chart
in this repo are local to this repo and don't flow back to opencode-docker.

## Design principles

### The AgentInstance controller

**The API saves intent; a controller applies it** (issues #138-#141,
[design/operator.md](design/operator.md)). Creating, editing or deleting an
instance runs every validation in the API (a bad request is still an
immediate `400`/`409`), then writes the change to the `AgentInstance`'s
spec with a fresh request ID (annotation `agenthive.io/request`) and
returns `202`. The controller, a controller-runtime manager in the same
binary, leader-elected through the Lease `agenthive-controller`, applies
it: namespace, sandbox, quotas and policies, credentials, restored config,
Helm install or upgrade. It records the outcome in status:
`observedRequest`, `reconcileError`, the apply's `steps`, and the
`Applied`/`Ready` conditions. Clients follow a change through the request
ID, or pass `?wait=true` (see [api/reference/](api/index.md)).

Task tracking runs in a separate leader-elected `agentrun` controller with
eight workers. This keeps task start and run checks from consuming the four
`agentinstance` workers that apply create, edit, restart and delete requests.
The controllers arbitrate with a per-agent, non-waiting lock: if the other
controller owns it, the request is retried after about one second. The record
is read again from the API server after acquisition. A second per-agent lock
protects one task-state check or cancellation at a time; API callers wait on
that lock only until their request context ends. Both lock maps discard idle
entries.

The run controller checks an agent only after its latest requested change is
applied, its record is initialized, and it is not stopping, deleting or in a
restore hold. It wakes on a new record, a task nudge or a change to the agent
StatefulSet, then requeues itself when task work remains. This lets a queued
task advance after a run ends or an edit is applied without making task state
part of the create/edit controller's worker pool.

Because the intent is stored before any work starts, an AgentHive restart
in the middle of a create, edit or delete doesn't orphan anything (issue
#108): the controller finishes it. An unfinished create always starts over
from a clean namespace, since restoring a saved config and the clone hook
only work on a fresh install.

**A failure keeps the wanted spec.** A cluster-side failure (a Helm error, a
quota rejection) isn't rolled back: the instance shows `Failed` (a create)
or `Degraded` (an edit) with the reason, and the controller retries with
backoff (5s up to 10 minutes) until another edit fixes it or the instance
is deleted. A failed create can be edited, to fix it.

**It acts only on new work**: a request it hasn't handled, a spec
generation it hasn't applied (a `kubectl edit`), an earlier failure, an
unfinished create, a deletion. There's no periodic re-render and no drift
correction, so a restart or resync never quietly applies fleet settings or
custom-skill content that only reach an instance when it's edited.

**Agent releases are rendered in two stages.** Helm renders the base chart,
then AgentHive's post-renderer applies typed additions to the single workload
marked `agenthive.io/role: agent`. No extensions are attached yet in this
release, but the always-on renderer validates the chart marker and `agent`
container contract before returning the unchanged manifest.

Custom pod labels live in `AgentInstance.spec.labels`. When the fleet setting
allows them, AgentHive passes them only to the agent's Kubernetes StatefulSet or task's Kubernetes Job
pod template; they never enter workload metadata or selectors. The StatefulSet
uses `OnDelete`, so editing labels changes its template and records
`RestartPending`; the running pod keeps its labels until restart. Disabling
the setting omits stored labels from the next render, and the next Update
removes them from the template.

**It keeps the phase current** by watching the agents' StatefulSets and
task Jobs (labelled `agenthive.io/instance-id` on the object, not the pod
template). Every change re-observes the instance: `status.workloadPhase`,
the combined `status.phase` (what `kubectl get agentinstances` shows), the
`Ready` condition, and, for a task, its result: the Job finishing is what
triggers capturing its output. The API reads the phase from status.

**The agent list reads a separate live-state cache.** It selects Kubernetes
Namespaces, StatefulSets, Jobs, Deployments, Pods and persistent volume claims
by `agenthive.io/instance-id`; Secrets and ConfigMaps are watched as
metadata-only objects. Cached results, including "not found", count for an
agent once its StatefulSet or Job carries the `agenthive.io/live-labels: "1"`
marker: Helm adds it in the same render that labels the agent's other
objects. The marker on the agent's namespace alone is not enough, because
AgentHive sets it before that render. Before the cache's first sync, or while an
agent has no authority marker, the list reads directly. During a watch relist
it serves the last synchronized snapshot. If a persistent workload reports
replicas but has no labeled pods in the cache, the reader checks pods directly
for that rollout. It also checks PVCs directly when the authoritative
StatefulSet refers to persistent volume claims but no labeled PVC appears in
the cache. The
BuildKit namespace follows its agent: the agent's marked StatefulSet makes
cached results authoritative there too.

**It says why a workload isn't ready** (issue #42). `status.workloadMessage`
comes from the agent's pod rather than the StatefulSet's replica count: the
first stuck container, init containers first (`agent: CrashLoopBackOff
(6 restarts, last exit 1)`, `agent: ImagePullBackOff (image …)`), or the
scheduler's reason when the pod isn't placed (`pod Unschedulable: …`). A
pod that's merely starting -- less than 5 minutes old, no restarts, no
image-pull, crash or failed-init state -- makes the workload `Provisioning`
(`starting: …`), not `Degraded`, so a volume that's still binding doesn't
look like a failure. Container restarts don't change the StatefulSet, so
the watch alone would leave that message stale: while a workload is
`Degraded`, `Provisioning` or `Unknown`, the controller re-observes it
every 15 seconds.

**A failed clone says which repository and why.** The clone Job (see
[One-time repository clone](#one-time-repository-clone)) writes a per-repo
report to its container's termination message as it goes: one line per
repository reached, `<index> ok`, `<index> skipped` (already cloned) or
`<index> failed <git's stderr tail>`. When the Helm install fails, the
controller reads that report from the failed Job's pod (which Helm leaves
behind, since the hook is only deleted on success) and records it as the
`Helm release` step's `items`, one per repository, with credentials in
http(s) URLs removed. A failed create's steps stay in status while the
controller tears down the attempt, so the namespace (and the Job's pod)
going away doesn't take the explanation with it; the next attempt's steps
replace them.

Deleting goes through the finalizer `agenthive.io/teardown`: the CR stays
(phase `Deleting`) until the controller has removed the Helm release, the
namespace and the sandbox, and released the name. For an instance with
`volumeRetentionPolicy: retain`, the first step is marking its volumes'
PersistentVolumes `Retain` (see [Retained volumes](#retained-volumes)).

### The cluster is the database

**"The cluster is the database."** Each instance's record is an
`AgentInstance` custom resource in AgentHive's own namespace
(`internal/instances/store.go`; CRD in
`charts/agenthive/templates/crds/`), not a row in a separate DB to run,
back up and migrate. `kubectl get agentinstances -n agenthive` (short name
`agi`) gives you the full inventory with its phases even if the UI is
down, and an etcd backup covers it. The CRD gives the records a schema:
create-only fields are immutable, and `metadata.name` must be the instance
ID. A task's captured output lives in a ConfigMap
`agenthive-task-output-<id>` owned by its CR, so CR reads stay small.

Records from before the CRD (ConfigMaps `instance-<name>`) were moved into
`AgentInstance`s by v0.4.0 on its first start, with the same ID and
namespace, and kept, labelled `agenthive.io/migrated=true`, as the fallback
for a downgrade for one release. Later versions delete those ConfigMaps on
startup (`Store.RemoveConfigMapRecords`, issue #142) and can't migrate a
record any more: if they find one that was never migrated (an upgrade that
skipped v0.4.0), they refuse to start, change nothing, and name the records
in the error.

See [Storage](reference/storage.md) for the current object inventory, sensitive-data
boundaries and retention behavior.

### Capability-map migration (v0.6.8)

v0.6.8 moves persisted capability settings from the legacy flat fields in
`AgentInstance.spec` into `spec.capabilities`. A record with no capabilities
map gets one built from the flat fields; an existing map remains authoritative,
and flat values it already overrides are dropped. The migration verifies that
effective settings are preserved before writing each record.

The startup path runs the migration before starting the controller and aborts
if any record cannot be migrated. The elected controller leader then performs
a full sweep and writes the `agenthive-capability-migration` Kubernetes ConfigMap
with `capabilities-map: v1` and the build version. v0.7.0 removes the
legacy flat capability properties from the CRD schema. Its Helm render guard
requires the completion marker when AgentInstances exist; startup also stops
with a clear error if the marker is missing. Fresh installs and clusters with
no AgentInstances are exempt, and startup writes the marker. Rollback below
v0.7.0 after this schema change is unsupported: roll forward. Re-creating
records from a `kubectl` backup used to tear down a live `hive-<id>` namespace
because Kubernetes drops `status` on create. From v0.8.5, the controller
adopts the namespace when its instance ID matches the re-created record and
updates the agent; earlier releases still delete it. If the namespace is
already gone, the record creates a fresh agent. A record backup alone is not
a complete restore ([#985](https://github.com/vadimzharov/agenthive/issues/985)).

The REST API continues to accept legacy flat capability fields as aliases,
but `spec.capabilities` is the stored form. Direct custom-resource writers
must use the map.

### Instance identity: name, ID and namespace

**An instance's name is a label, not a cluster object name** (since
v0.3.0, issue #110). At `Create` every instance gets an immutable random
**ID**: 12 characters from Kubernetes' own `generateName` alphabet
(`bcdfghjklmnpqrstvwxz2456789`: lowercase, no vowels so it can't spell a
word, no look-alikes like `0`/`o` or `1`/`l`), about 1.5×10¹⁷ possible
values. Everything AgentHive creates for the instance derives from the ID,
never from the name:

| What | Value |
|---|---|
| Namespace | `hive-<id>` (`StoredSpec.Namespace`) |
| Helm release | `hive-<id>`, the same as the namespace (`releaseName()`), so chart object names (`{{ .Release.Name }}-…`) never depend on the name |
| k8s sandbox namespace | `hive-<id>-sandbox` |
| Default public hostnames | `hive-<id>-ui` (opencode's UI), `-tty` (Claude/Codex main UI, opencode's terminal), `-browser`, `-code`, on the Settings default domain |
| Namespace labels | `agenthive.io/instance-id=<id>`, `agenthive.io/instance=<name>`, `app.kubernetes.io/managed-by=agenthive` |

Why: with the name as the namespace, two users could never both have a
`dev` agent, a user-chosen string became a cluster-scoped object name (so
names could squat or probe namespaces), and a name could never be changed.
Every cluster-facing call goes through `spec.Namespace`/`releaseName()`;
the name is only the API path segment, `spec.name` and the
`agenthive.io/instance` label. The `AgentInstance` is named by the ID.

**The name is reserved before anything is created.** With random
namespaces and ID-named CRs, nothing in the cluster would stop two
concurrent creates of one name, so a **name claim** does: a ConfigMap
`agenthive-name-<name>` holding the ID, created atomically before the CR.
Of two concurrent creates exactly one wins; the other gets `409`. Once the
CR exists, the claim gets an ownerReference to it, so deleting the CR
frees the name even if nothing else does. A claim with no CR that's over a
minute old is left over from a create that died in between, and is
replaced. Writes are keyed by ID, so a late write for a deleted instance
can't land on a newer one that reused its name.

**AgentHive never adopts a namespace it didn't create for that
instance.** The create refuses an existing `hive-<id>` (it picks IDs whose
namespace and sandbox namespace are free, and the create itself is strict),
and every later update or sandbox re-enable checks the
`agenthive.io/instance-id` label before touching an existing namespace.

**Pre-v0.3.0 instances** (`instance-<name>` ConfigMap records without
`namespace`) have to be migrated with
[`agentic-migrate-v0.3.md`](../agentic-migrate-v0.3.md) on v0.3.x before
upgrading past v0.4.0: like any record that was never moved to an
`AgentInstance`, one left over makes AgentHive refuse to start (see above).
v0.3.x and v0.4.0 skipped such records and kept their names reserved.

### Secret material never round-trips

**Secret material never round-trips through AgentHive's own
storage.** An admin-supplied SSH key or env secret is written once,
directly into a Kubernetes `Secret` in the target namespace (see
`internal/instances/secrets.go`), and the stored spec only remembers
*that* it's configured (`hasSshKey: true`, `envSecretKeys: [...]`), never
the value. Rotating a key is "upload a new one", not "edit the old
value" -- there's nowhere AgentHive could show you the old value from.

### Credentials library

**Credentials library.** SSH deploy keys and env-var bundles (`GH_TOKEN`,
an LLM gateway API key, ...) are created once by name (`internal/credentials`,
"Credentials" button in the UI) and attached to any number of instances
by reference -- the raw value is typed once, not re-pasted per instance.
Actual values live as a Secret in AgentHive's own namespace; attaching
a credential to an instance copies its current value into that instance's
own ssh/env Secret at create/update time. Deleting a credential still in
use by an instance is blocked (409, naming which instance) rather than
silently breaking that instance's next edit. See `internal/credentials`'s
package doc comment for the security tradeoff this introduces (AgentHive's
own namespace is now a standing store of secret material, not
just a pass-through).

### The instance chart is embedded in the binary

**The agenthive-instance chart is embedded in the binary**
(`charts/embed.go`, via `go:embed`), extracted to a temp dir at startup
and loaded with Helm's chart loader. AgentHive ships as one binary +
the static `web/` assets -- no separate chart ConfigMap/volume to keep in
sync with the binary.

### Changes are applied in the background

Create, update and delete return `202` once the change is saved; the UI
follows it (issue #147). The create dialog closes as soon as the fast
pre-flight check passes (`POST /api/instances/check`), and the new instance
is listed right away as `Provisioning`. The edit dialog stays open on
"Applying…" and lists the apply's steps until the controller reports, so a
failure shows in the dialog with the form intact; "Close, keep applying in
background" leaves it. While any instance is `Provisioning`, `Updating` or
`Deleting`, or has a step running, the list refreshes every 2 seconds. The
agent page's Status tab shows the latest change's steps and the
conditions, plus a live view of the instance's namespace from `GET
/api/instances/{name}/details`: its pods and containers (with the log tail
of a crash-looping or failed container), PVCs and recent events. That view
is read from the cluster on each call, every 4 seconds while the tab is
open, and is never part of the instance list. Instance-list formatting
reads current instance state concurrently, shares overlapping list work,
and briefly caches the result (2 seconds). Provisioner writes and controller
status updates invalidate that cache so changes appear on the next list
request.

### Edits don't restart a working pod, except a stuck one

Agent StatefulSets use the `OnDelete` update strategy (issue #56). A Helm
upgrade from `Update` only changes the pod template, and the pod keeps
running on the old revision until it's deleted. A healthy pod may hold a
live tmux session the admin is in the middle of, so AgentHive reports
`restartPending` and leaves the restart to them.

A pod that never came up on the old template has nothing to lose, and the
edit is most likely the fix. Making the admin save the fix and then also
find the restart button was a trap (issue #37). So after the Helm upgrade,
the controller's `replaceStuckAgentPods` (`internal/instances/stuckpod.go`)
gracefully
deletes an agent pod when all of these hold:

- the StatefulSet has observed the new spec (`observedGeneration >=
  generation`) and the pod's `controller-revision-hash` differs from its
  `updateRevision`, so the save really changed the template and the pod
  doesn't run it yet;
- the pod isn't terminating and isn't Ready;
- it's stuck: a container waiting on a reason that won't resolve by itself
  (`CreateContainerError`, `CreateContainerConfigError`, `ImagePullBackOff`,
  `ErrImagePull`, `ErrImageNeverPull`, `InvalidImageName`,
  `CrashLoopBackOff`, `RunContainerError`), `Unschedulable`, or `Pending`
  for over 5 minutes with nothing running (e.g. a volume that never
  attaches).

A pod that is merely still starting (an init container cloning a repo, a
readiness probe not passed yet) doesn't match. The delete is graceful, like
Restart, so the RWO PVCs stay exclusive. It's best-effort: a failure is
logged and leaves the instance exactly as without this step (restart
pending), and never fails the save. The deleted pods are recorded in
status and come back as the instance's `replacedStuckPods`, which the
Agents page shows as a notice. Task mode is skipped.

### Per-agent node scheduling (issue #793)

The admin-only `GET` and `PUT /api/settings/node-scheduling` setting allows
users to set node selectors and tolerations on individual agents. It is off
by default. There are no fleet-wide or agent-definition defaults: scheduling
choices belong to each agent, while the setting gives admins a platform-wide
control over whether users may make them. Affinity is out of scope.

The effective selector and tolerations are empty while the setting is off.
The same effective values feed both chart rendering and the update
fingerprint, so an agent with saved values shows **Update available** when
an admin turns the setting off. Changing the setting does not re-render
running agents. On the next edit or **Update**, AgentHive clears the saved
values and leaves them out of the render; turning the setting back on later
does not restore them. This avoids silently reapplying values that are no
longer allowed. The API rejects requests that set non-empty values while
the setting is off.

When enabled, the values apply to the agent's Kubernetes StatefulSet, task
and clone Kubernetes Jobs, buildkitd Kubernetes Deployment, and registry
capability Kubernetes Deployment. The
registry capability gets them through its chart template data, like other
capability values, so its separate workload follows the same placement as
the agent.

### Copying an instance's password

**Copy an instance's password from the UI.** `Provisioner.GetPasswords`
reads the already-generated `OPENCODE_SERVER_PASSWORD`/code-server
password Secrets back out and returns them over `GET
/api/instances/{name}/password` -- the one deliberate exception to "a
password never round-trips back out of AgentHive's own storage"
(see "Secret material never round-trips..." above), justified because
an admin who can already create/edit/delete the instance can already
derive the same value with `kubectl get secret`; this just saves the
trip. Only ever fetched on click (never preloaded for the whole table)
via a "Copy password" button per row.

## Multi-user: identity, ownership, isolation

The full design is in [design/multi-user.md](design/multi-user.md). This
section summarises what's implemented.

**Identity.** Every request produces one `Identity` value regardless of how
the user authenticated: `subject` (stable, mode-prefixed: `none:`,
`local:alice`, `jwt:<issuer>#<sub>`, `header:<user>`), `email`, `name`,
`via` (`none`, `local`, `proxy-jwt`, `proxy-secret`, `oidc`, `api-key`, or
`proxy-token` for terminal/browser path tokens). The authenticator chain is in `internal/apiserver/auth.go`.
Everything downstream (role, route check, owner check) only sees the
`Identity`, so adding a new auth mode never touches authorization code.

**OIDC mode.** Unlike `local` accounts or `proxy` mode (which trusts a
separate authenticating proxy), `oidc` has AgentHive run the OpenID Connect
authorization-code flow directly with one identity provider. It uses PKCE,
state and nonce, then creates AgentHive's own signed session cookie. OIDC
subjects reuse `jwt:<issuer>#<sub>`, so moving from proxy-JWT to OIDC with the
same issuer preserves ownership.

**Local accounts alongside OIDC.** With `auth.local.enabled`, the OIDC
deployment also accepts local username/password sessions. The session cookie
records which authenticator issued it, so requests are checked only against
that method; disabling local auth invalidates local sessions and local API
keys. Local identities keep their `local:<username>` subject, separate from
OIDC's `jwt:<issuer>#<sub>` identity, and roles are resolved using the
matching method's administrator settings. Local accounts bypass the IdP's
MFA, offboarding and allowed-group/domain restrictions.

**Roles.** Two roles: `admin` and `user`. In `auth.mode=none` every caller
is `admin`. In `auth.mode=local` admins come from
`auth.local.adminUsers` (htpasswd has no groups); in combined OIDC mode,
local sessions use that list while OIDC sessions use the OIDC admin mapping.
In `auth.mode=proxy`
admins come from `auth.adminGroups` (group membership) and
`auth.adminUsers` (static list, case-insensitive). The legacy keys
`auth.proxy.adminGroups` and `auth.proxy.adminUsers` still work for proxy
mode. A non-empty legacy list takes precedence over its top-level
counterpart; otherwise the top-level list is used. Roles are computed
per request from the current configuration, not stored.

**Route access levels.** Every route is registered with a required access
level: `public` (no auth), `user` (authenticated), `userFiltered` (own
items only), `owner` (resource owner or admin), `admin`. A route without a
level fails at startup. The full table is in
[design/multi-user.md §2.2](design/multi-user.md#22-route-by-route-table).

**Ownership.** Every instance has `spec.owner` (the creator's subject). Its
`AgentInstance` resource gets the label `agenthive.io/owner=<owner-key>` (a
short hash of the subject, since label values can't hold an email or `:`). Non-admin users
see, open and change only their own instances. Someone else's instance
returns `404` with the same body as a non-existent ID. Admins reach every
instance; access to another user's sensitive routes (terminal, shell,
browser, password, logs) is audited with `"crossUser": true`.

**Per-owner name claims.** Instance names are unique per owner, not
globally. The name claim ConfigMap is `agenthive-name-<owner-key>-<name>`,
where `<owner-key>` is a short hash of the owner's subject. Two users can
each create a `dev`. On upgrade, old global name claims (`agenthive-name-<name>`)
are kept for rollback safety; new instances only use per-owner claims.

**ID-based routes.** Instance routes take the ID (`/api/instances/{id}/…`),
not the name. A `{name}` alias exists for one release: if a path segment
isn't a known ID, it's resolved as a name among the caller's own instances,
with `Deprecation` and `Link` response headers.

**Credentials, repositories and saved configs.** Each has a stable ID and an
`owner`; credentials and repositories also have a `shared` flag (set only by
an admin, on their own or unowned objects). Instance specs reference
credentials and saved configs by ID (`sshCredentialId`, `envCredentialIds`,
`capabilities.buildkit.registryCredentialIds`, `restoreConfigFromId`).
The name fields `sshCredentialName` and `envCredentialNames` are still
accepted on create and edit, and are resolved among the credentials the caller
may use. Names are unique per owner, enforced with claim ConfigMaps
(`agenthive-credname-<owner-key>-<name>`), the same way as instance names.
Saved configs are personal only and never shared; new ones are stored as
`<id>.*` files, while configs that existed before the upgrade keep their
`<name>.*` files. A startup migration adds IDs and owners (`none:`, unshared)
to pre-existing objects and fills credential IDs into instance specs; errors
on single objects are logged and never block startup.

**Field gating.** Non-admin users can't set hostname overrides, buildkit,
the k8s sandbox, or pick a runtime class outside the admin's allowlist by
default, and can only use the default agent image and catalog tools images. An admin controls
what's allowed via `PUT /api/settings/user-field-gating`. The gated fields
are refused with `403` naming the field.

**Network isolation between users.** When
`networkPolicy.exposedPorts` is `restricted` (only effective with `local`
or `proxy` mode), each instance namespace gets a default-deny ingress
policy allowing traffic only from its own namespace, its sandbox,
AgentHive's namespace, and configured peers (`ingressFrom`). On Cilium's
Gateway API, `ciliumGatewayIngress: auto` adds a `CiliumNetworkPolicy`
per namespace to allow the host-network Gateway proxy. Standard
`NetworkPolicy` objects require a CNI that enforces them (Calico, Cilium,
kube-router).

**Egress presets.** The `EgressPreset` CRD stores named, reusable lists of
egress allow rules. The fleet **Agent egress** switch (Open or Restricted,
stored in `NetworkPolicySetting.AgentEgress`) controls whether agents get
egress policies. Under Restricted, `agentegress.go:applyEgress` writes per
agent a default-deny, DNS allow, capability allow policies, and preset
policies. Each capability's `agent.egress` entries become separate allow
policies (not mergeable into presets). The policy builder
(`egresspolicy/builder.go`) produces standard `NetworkPolicy` objects for
all CNIs and `CiliumNetworkPolicy` objects for host-name rules and
`kube-apiserver` entity rules. Preset changes apply live via
`ReconcileAllAgentEgress` after every preset mutation. Built-in presets
(**Internet only**, **Unrestricted**) are seeded at startup by
`egresspresetseeds/seed.go`.
The build namespace (`hive-<id>-build`) gets its own policies from the
agent's **build egress** presets (`capabilities.buildkit.buildEgressPresets`,
defaulted from the buildkit fleet setting), and the chart's buildkitd
NetworkPolicy is ingress-only so it can't widen them. The sandbox namespace
gets the agent's presets. A parent's `childEgressPresets` (AgentHive access)
bounds what its children may select. An apply that fails sets
`EgressPoliciesApplied=False` on the agent, and a one-minute loop
(`RetryFailedAgentEgress`) retries only those agents. The full design is in
[the egress presets design note](design/egress-presets.md).

### AgentHive access and child agents

The core `agenthive-access` capability gives an agent an instance-scoped
API key. The key acts as its current owner but can manage only the agent's
direct children. It can create task or persistent children, follow their
tasks, and read their output. It can read the parent's own spec and list
owner-visible resources so it can choose what to attach. Route classification
and instance-key resolution enforce this scope; the OpenAPI document is
filtered to the routes available to the key. A child cannot enable the
capability, so child lineage is limited to one level.

AgentHive writes the generated key once into a Kubernetes Secret in the
agent namespace and stores only its digest in the control plane. The chart exposes the URL and instance ID through `AGENTHIVE_URL` and
`AGENTHIVE_INSTANCE_ID`. The key is mounted as a file at
`/etc/agenthive/access/api-key`, which the `ah` CLI reads automatically. The key has no expiry and is revoked when the capability is
disabled or the parent is deleted; an owner can rotate it, which restarts
the workload. The in-cluster API call uses HTTPS and the CA path in
`AGENTHIVE_CA_FILE`. Under the proxy-only control-plane NetworkPolicy,
AgentHive access namespaces are admitted on the HTTPS port.

**The `ah` CLI** is built alongside the AgentHive binary (`cmd/ah/`) and
shipped in the same image. The Dockerfile builds `ah` for each supported
platform (`linux-amd64`, `darwin-amd64`, `darwin-arm64`) and places them
in the CLI directory. In agent pods, the `ah-install` init container
(`ah install --to /opt/agenthive/cli`) copies the `ah` binary from the
AgentHive image into `/opt/agenthive/cli/ah`, which is on the agent's
`PATH`. The server serves the builds publicly at
`GET /downloads/ah/{platform}` for local coding agents to download.

Every child stores its parent ID in its Kubernetes AgentInstance custom
resource spec. Children inherit
the parent's owner, count toward its concurrent-child limit, and are removed
when the parent is deleted. Deletion is refused if any child has deletion
protection enabled. Finished task children are cleaned up after the fleet
`finishedChildTTL` (24h by default); persistent children stay until deleted.
The instance key may attach resources visible to the owner, including
credentials and saved configs that can contain CLI logins, so the capability
can extend credential reach through children. The generic built-in skill
directs the agent to the live, scope-filtered OpenAPI document and built-in
docs rather than a version-independent public API description.

## Agent types and images

### Multiple agent types (`agentType`)

**Multi-agent-type support: `agentType` (`opencode` | `claude`), create-
only.** AgentHive can now provision Claude Code instances
(`agents/claude/` in this repo -- a from-scratch image, not an upstream
Anthropic one, built the same way the AgentHive binary itself is)
alongside opencode ones, through the *same* chart and the *same*
Provisioner/buildValues code path. The abstraction is deliberately
small: `internal/instances/agents.go`'s `agentProfiles` registry holds
just what AgentHive needs to know *before* values reach the chart
(default image, and whether this type even has an opencode.json-shaped
config mechanism -- `SupportsOpencodeConfig`, false for Claude, so the
opencode.json UI section hide themselves and `buildValues`
skips generating a ConfigMap nothing would read). The chart itself
stays almost entirely agent-agnostic: `agentType` only branches the
StatefulSet's *main container* (image launch mechanism, mount paths,
port), in `templates/statefulset.yaml` -- every other template
(workspace PVC, the pre-install clone Job, buildkitd, codeServer,
Service/Ingress/HTTPRoute) was already generic enough to need zero
changes, since they already only depended on the shared `app: opencode`
pod label and `.Values.image.*`, never on what's actually running
inside.

Claude Code has no bundled web server the way opencode does, so its
"native" port is a terminal instead: the image bakes in `tmux`+`ttyd`,
and the main container's entrypoint execs `ttyd --writable tmux
new-session -A -s agent claude` -- `tmux new-session -A` specifically
so multiple browser tabs/reconnects attach to the *one* live session
instead of ttyd spawning a fresh `claude` process per connection (ttyd's
normal behavior, which would otherwise kill/fork the actual working
session on every reconnect). `ANTHROPIC_API_KEY` reaches it exactly the
way `LLM_API_KEY` already does -- an attached env credential, no
new secret-handling path. ttyd's own `-c user:pass` flag is wired to
the same per-instance `serverPassword` already used for opencode's
basic auth (same thin-guard caveat) -- deliberately not left unauthed
by default, since a terminal is a materially bigger blast radius than
opencode's constrained web UI (shell-out risk from most of these CLIs,
not just "chat with the agent").

Since v0.7.1, ttyd doesn't start tmux directly: it runs `agenthive-session`,
a launcher script the instance chart mounts from its entrypoint ConfigMap.
With no argument it attaches the `agent` tmux session (creating it if
needed); with ttyd's `?arg=<name>` it attaches that session instead, which
is how the UI's terminal tabs work. `POST /api/instances/{id}/sessions` runs
the same script through `exec` with `AGENTHIVE_SESSION_DETACH=1` to create
a detached session, and `DELETE` runs `tmux kill-session`. The launcher
starts the agent's CLI in the session (`opencode attach` on v1 or
`opencode --server` on v2, selected from `opencode --version`), so every tab shares the
workspace, the container and its memory limit.

`agentType` is create-only, like `cloneRepo`'s fields -- no
`UpdateRequest` field exists for it at all. Changing it in place would
mean swapping the main container's image/launch/mount layout entirely
under an existing StatefulSet; recreate the instance instead. Verified
live end to end on a real cluster: default (`agentType` unset/
`opencode`) confirmed as a pure no-op regression check against the
already-running `k8s-homelab` instance (untouched, same pod, same age,
still reachable, after the v0.7.0 rollout); a fresh `agentType: claude`
instance confirmed with `claude --version` succeeding inside the
container, and the ttyd terminal page (real `<title>ttyd - Terminal
</title>`/xterm.js content, not just an HTTP 200) served correctly
through basic auth over the actual Gateway route. Not yet verified: an
actual interactive Claude Code session over that terminal (needs a
real `ANTHROPIC_API_KEY` and a WebSocket-capable client, neither
available in this environment) and every combination of `agentType:
claude` with `capabilities.buildkit`/`cloneRepo` (each
verified independently against opencode already; not re-verified
pairwise against Claude).

Deliberately deferred, not forgotten: the earlier design discussion
landed on letting *any* agent type -- including opencode -- pick
"native UI" vs. "terminal" per instance, via a shared, reusable ttyd
sidecar rather than baking ttyd into each agent's own image. This
increment ships agent-type-determines-interface instead (opencode is
always native, Claude is always terminal) -- simpler to ship and verify
first; the shared-sidecar refactor is the natural next step once a
third agent type makes the duplication actually annoying. (The
StatefulSet/Service/Ingress/HTTPRoute objects being literally named
`opencode` regardless of `agentType` was later fixed by issue #38 --
see "Per-agent workload names" below.)

### Codex CLI, the third agent type

**Codex CLI as a third agent type -- added specifically to pressure-test
whether the abstractions above actually generalize, not because two
agents happened to make them look clean.** `agents.go` needed exactly
the "one entry here, one chart branch" its own doc comment already
promised: `AgentCodex`, `node:22-alpine` (same reasoning as Claude --
no vendor image of its own either), npm-installed into `toolsImage`
(`agents/agent-tools/Dockerfile`'s `fetch-codex-cli` stage, identical
shape to Claude's own `fetch-claude-cli`). Both CLIs later moved to
the agent-runtime image (#125), and agent-tools no longer ships them
(#161). Since #640, the built-in definitions install pinned CLI packages
from npm onto the data volume at startup; the runtime image no longer
contains either CLI. `codex exec "<instructions>"
--dangerously-bypass-approvals-and-sandbox` confirmed task mode's
one-shot-invocation assumption genuinely generalizes -- the real,
documented non-interactive flag, found by reading Codex's own docs, not
assumed from the other two agents' shape. Persistent mode wraps bare
`codex` in the same ttyd+tmux pattern Claude's branch already
established (no native web UI either way).

Doing this for real, not hypothetically, surfaced four latent bugs the
first two agent types had been quietly hiding by only ever excluding
"claude" by name instead of actually meaning "not opencode": the
opencode-terminal fail-guard and render-guard (both chart-side and in
`capabilities.go`'s `Validate`), the embedded-terminal proxy's service
routing (`ResolveTerminalTarget`), and the create dialog's `-ui`/`-tui`
hostname suggestion all had to be fixed to check the right condition.
Each would have quietly misbehaved for Codex -- a dangling Service
pointing at a port that doesn't exist, a 400 where a working terminal
should be, a suggested hostname implying a web UI that was never going
to exist -- exactly the kind of gap a true third data point catches
that two never will.

LLM gateway integration turned out to be the one place the existing
two-mechanism split (opencode's generated JSON config, Claude's plain
env vars) had no obvious third slot: Codex needs its own generated system
config at `/etc/codex/config.toml` (`internal/instances/codex_config.go`,
`buildCodexConfigTOML`, `AgentProfile.SupportsCodexConfig` -- a
deliberately separate mechanism, not forced to share opencode's). Codex
layers its writable, PVC-backed `~/.codex/config.toml` over that system
config, so user project trust, MCP settings, and `/model` selections
persist without AgentHive overwriting them. AgentHive owns the lower-priority
`model_providers.llm` gateway provider, `model_provider`, and default model;
`llm` is reserved because a same-named user provider replaces the system
provider rather than merging with it. A user-selected model continues to win
if the gateway model list changes, with Codex reporting an unavailable model
on the next request instead of silently resetting the choice. Two things
about it only verification against a real endpoint caught, not documentation:
`wire_api = "chat"` (an older third-party guide's advice) is flatly rejected
by the installed Codex version ("no longer supported"); `wire_api =
"responses"` is the only accepted value, confirmed correct by also curling
the same LiteLLM `/v1/responses` endpoint directly (a real `200`, a real
completion) -- but `codex exec` itself still consistently hit a real `429`
from the same endpoint for the specific model alias in use on this cluster,
an external rate-limit/capacity issue between Codex's own request pattern and
that LiteLLM deployment, not a bug in the generated config. Left as
`wire_api = "responses"` (the only correct value) with generous
`stream_idle_timeout_ms`/`stream_max_retries` added so a real failure surfaces
as a clean "exceeded retry limit, last status: 429" instead of an opaque
reconnect loop -- documented here rather than silently reverted, since the
mechanism is confirmed correct and the failure mode is outside this project's
control either way.

**Codex downloads live on the data volume.** The entrypoint moves
`~/.codex/packages` to `~/.cache/codex/packages` and `~/.codex/.tmp` to
`~/.cache/codex/tmp` with symlinks. The `config` PVC therefore keeps user
configuration and sessions without the large, re-downloadable daemon package
or temporary plugin marketplace data; saved configs do not copy that payload.
Existing real directories are removed at startup before the links are created.
The `data` PVC is mounted at `~/.cache` for both persistent instances and task
jobs. Live Codex 0.171 verification confirmed the CLI's managed package install
follows the symlink: the 423.5 MiB daemon package resides on the data volume
while `~/.codex` remains about 1.4 MiB.

**Terminal uploads share the Data volume.** Persistent agent pods store uploads
in `agenthive-uploads` inside the existing Data mount, exposed to the agent as
`$AGENTHIVE_UPLOADS_DIR`. The directory is created on the first upload, so a
full Data volume cannot prevent pod startup. This adds no PVC: uploads share
Data's existing persistence and capacity. Task Jobs do not expose uploads.

**In-pod self-updates disabled.** The system config always includes
`check_for_update_on_startup = false` (issue #180), placed as a top-level
TOML key before any `[table]` header so it is not absorbed into a table. This
prevents Codex from attempting an `npm install -g @openai/codex` self-update
inside the pod — which fails with an npm ICU error in the node:22-alpine
runtime and would bypass AgentHive's controlled image rollouts. The entrypoint
also sets `updater.autoUpdateEnabled = false` in the managed app-server
settings so the daemon does not download a new ~420 MiB package over the
pinned CLI version installed on the data volume. This does not disable the
shared daemon,
plugins, or the CLI's initial installation of a missing daemon package.
The same system config defaults Codex to `sandbox_mode = "danger-full-access"`, exposes all

environment variables to shell commands, and sets `tui.alternate_screen = "never"`.

### Per-agent-type default image

**Settings panel: admin-overridable image and resource defaults.**
Picking an agent type in the create form used to leave the Image fields
blank, forcing you to type the right repository/tag by hand every time.
The **Agent images** tile manages image defaults, while **Agent resources**
stores four per-definition CPU and memory values in the `agent-settings`
ConfigMap. Resource values are merged with definition resources when an agent
is rendered and do not mark the definition as edited. A one-time migration
moves resource-only built-in definition edits into settings and leaves
definitions with other edits intact for manual migration. The create form
auto-fills Repository/Tag from
these defaults when an agent type is picked.

### Vendor images plus the agent-tools toolbox

**Agent pods can run the unmodified upstream vendor image
(`ghcr.io/anomalyco/opencode`, plain `node:22-alpine`) instead of a
custom-built wrapper, with missing tools (kubectl, helm, git, the
`claude` CLI itself, ...) supplied by an init container instead of a
Dockerfile.** Kubernetes Image Volumes (`spec.volumes[].image`, KEP-4639)
can mount an OCI image without copying its files. Support depends on both
the Kubernetes API server and each node's container runtime. The chart
therefore keeps `instanceDefaults.toolsDeliveryMode` at `copy`, which works
on every cluster; admins can set `image-volume` as the default for new
agents after checking support. An explicit per-agent choice wins, and
existing agents keep their stored mode. An API server may silently drop an
unsupported image volume, leaving the agent to fail at startup. See the
[image-volume delivery behavior](#agent-tools-delivery-mode-copy-or-image-volume)
and the install guide's server dry run and test-agent check.

`agents/agent-tools/Dockerfile` builds the shared toolbox, two different
ways depending on what each tool actually needs: statically-linked Go
binaries (`kubectl`, `helm`, `crane`, `buildctl`) are plain file copies
with zero runtime dependency on whatever they end up mounted into;
everything apk-installed (`git`, `curl`, `bash`, `jq`, `python3`,
`tini`, `su-exec`, `shadow`, `tmux`, `ttyd`, ...) is installed into an
*alternate apk root* (`apk --root`) so the whole shared-library
dependency closure comes along, safe only because the vendor images are
confirmed to be the same Alpine 3.24.x branch (same musl ABI). The
`claude` CLI itself is npm-installed in a `node:22-alpine` build stage
specifically (not this image's own Alpine base) so its ABI matches the
actual vendor runtime it's copied into. One real gap found this way:
git's HTTPS remote helper lives outside its normal exec-path lookup,
needing `GIT_EXEC_PATH` set explicitly, or `git clone https://...` fails
with "remote helper 'https' aborted" -- caught by actually running a
real clone through the injected toolbox, not just checking `--version`.

`templates/statefulset.yaml`'s new `agent-tools-copy` initContainer
populates a shared `emptyDir` from `toolsImage` before the main
container starts; when the source image has GNU tar as `gtar` and
`sync -f`, the copy flushes that volume after each 8 MiB of archive
records. Custom images without them keep the original tar-stream behavior.
`tar` itself stays BusyBox: GNU tar can't unpack into the root-owned volume
as UID 1000, and agents on an older chart unpack with `tar`. One file can exceed a step because archive
checkpoints fall between tar records. The main container mounts the
result read-only and gets it onto `PATH`/`LD_LIBRARY_PATH`/`GIT_EXEC_PATH`
via pod env (everything
that used to be a Dockerfile `ENV` line, moved to values that don't need
a rebuild to change). The vendor images' own ENTRYPOINT knows nothing
about the chown-then-drop-privileges dance the old custom images baked
in, so `command` now points at an injected `tini` running an entrypoint
script delivered via a ConfigMap (`files/agent-entrypoint.sh` with per-agent startup logic in each
definition’s `setup` field) instead of something `COPY`'d into an
image -- same root-then-`su-exec` shape as before, except the user/group
now gets *created* fresh every boot (`addgroup`/`adduser`) rather than
renumbered, since the vendor image's filesystem is pristine on every
pod start and the user never pre-exists. One real gotcha caught live:
`node:22-alpine` already ships a `node` user/group at uid/gid 1000, so
creating `claude` at the same ids collided (`adduser: unknown group
claude`, because `addgroup` had silently failed) until the entrypoint
also ran `deluser node`/`delgroup node` first -- the exact fix the old
custom image already had baked in at build time, just moved to boot time.

Both the fleet-wide default (Settings panel: "Agent tools image" tile)
and a per-instance override (create/edit dialog's "Agent tools image"
fieldset, next to the main "Image" one) are wired the same way the main
per-agent-type image already was -- `AgentSettingsStore.GetToolsImage`/
`SetToolsImage`, a flat global key pair in the same `agent-settings`
ConfigMap (not per-agentType, since both types share one toolbox),
`GET`/`PUT /api/settings/tools-image`, and `ToolsImageRepository`/
`ToolsImageTag` on `CreateRequest`/`UpdateRequest`/`StoredSpec` mirroring
`ImageRepository`/`ImageTag` exactly. Changing the fleet-wide default
takes effect on the next instance created, with no AgentHive
redeploy needed -- used during this feature's own live testing to patch
a broken first build of the tools image (`FROM scratch` has no `sh`,
so the init container's own copy command couldn't run) without a second
AgentHive rebuild/rollout.

Verified live end to end against the real cluster for both agent types,
using the raw vendor images with no overrides beyond pointing
`imageRepository`/`imageTag` at them: a real opencode instance on
`ghcr.io/anomalyco/opencode` came up with PID 1 as the injected `tini`,
the `opencode` process running as uid 1000 (confirmed via `ps`, not just
assumed), `kubectl version --client` and a real `git clone` over HTTPS
both working, and the opencode web server itself answering (401 without
credentials, 200 with the real generated password -- not just "process
didn't crash"); a real Claude instance on plain `node:22-alpine` came up
the same way, `claude --version` reporting a real version, and `ttyd`
listening with the injected Basic-auth credential wired in. The old
custom-built images (`agents/claude/Dockerfile`, the separate
`opencode-docker` repo's `Dockerfile`) still exist and still work if
pointed at deliberately -- nothing in the chart requires the vendor
image specifically. Both `agents.go`'s hardcoded `AgentProfile` defaults
and this chart's own `values.yaml` default now point at the vendor
images (`ghcr.io/anomalyco/opencode`, `node:22-alpine`) -- confirmed live
with a zero-override instance creation after clearing a pre-existing
Settings override that was shadowing the new Go defaults (the
definition-backed values always win over the hardcoded ones, by
design -- see `AgentSettingsStore.Get`).

> **Note (current behavior):** the fleet-wide agent-tools image is no longer a single
> Settings value. It is now a catalog on the **Harness** page
> (`GET`/`PUT /api/settings/harness-tool-images`, see [api/reference/](api/index.md)); the
> `/api/settings/tools-image` endpoint mentioned above no longer exists. The chart's
> `instanceDefaults.toolsImage` only seeds that catalog the first time it is read.
>
> Since issue #102 the toolbox is also no longer what boots the pod: tini,
> su-exec, tmux, ttyd and the agent CLIs come from the always-mounted
> agent-runtime image, and the toolbox is optional. See
> [Agent runtime and optional toolbox](#agent-runtime-and-optional-toolbox).

> **Toolbox variants.** The Harness catalog ships Developer, Minimal and
> Kubernetes images. The Developer image is built from
> `agents/agent-tools/Dockerfile`; Minimal and Kubernetes are separate target
> stages in `agents/agent-tools/Dockerfile.variants`. A single
> `agent-tools-vX.Y.Z` release publishes all three images. The catalog's
> declared command lists let AgentHive check capability requirements before
> creating or updating an agent.

### Agent-tools delivery mode: copy or Image Volume

**Toolbox delivery can use init-container copy or Kubernetes' native Image
Volume.** `StoredSpec.ToolsDeliveryMode` stores the resolved mode for each
agent. The chart's `instanceDefaults.toolsDeliveryMode` is read whenever
AgentHive starts; it defaults to `copy` and applies only when a new agent has
no explicit choice. An explicit choice wins. Existing agents keep their
stored mode, including when updated. `copy` uses an `agent-tools-copy`
initContainer to copy the toolbox filesystem into an `emptyDir`. `image-volume`
mounts the toolbox image directly through `spec.volumes[].image` (stable since
Kubernetes 1.33), without a copy init container. It requires support from both
the Kubernetes API server and the container runtime on the node. The API server
can silently drop an unsupported volume, leading to a startup error; the
[install guide](admin/install.md#toolbox-delivery-for-new-agents) describes a
server dry run and a test agent.

Implementation-wise, both templates/statefulset.yaml and
templates/task-job.yaml compute `$toolsMount`/`$toolsBin`/`$toolsRoot`
Helm vars once at the top of the file and use them everywhere a path
under the agent-tools mount was previously hardcoded (PATH,
LD_LIBRARY_PATH, GIT_EXEC_PATH, tini's own command path, the
volumeMount itself) -- needed because the two modes produce genuinely
different directory shapes: "copy" merges toolsImage's `/opt/agent-
tools` and `/opt/agent-tools-root` into one mounted tree (the emptyDir
root, with the apk-root's contents nested under a `root/` subdirectory
of it), while "image-volume" mounts the WHOLE image rootfs at one
path, where `/opt/agent-tools` and `/opt/agent-tools-root` are
siblings, exactly as they are inside the image -- confirmed via a real
pod exec before writing a single template line, not assumed from the
Dockerfile alone.

Verified live end to end against k8s-03 for both opencode and Claude
Code: `toolsDeliveryMode: image-volume` reached Running with zero
initContainers and the `agent-tools` volume genuinely typed `image`
(not `emptyDir`) on the real pod spec; `kubectl exec` confirmed
`kubectl`/`helm`/`crane`/`buildctl`/`git` (opencode) and
`claude`/`tmux`/`ttyd`/`tini` (Claude Code, PID 1 -- ttyd's own log
showed it actually listening) all resolve correctly through the
rewritten PATH/GIT_EXEC_PATH, and confirmed `toolsDeliveryMode: copy`
(the default, omitted entirely) still works unchanged -- a deliberate
regression check, not assumed safe just because the diff looked
mechanical.

### Agent runtime and optional toolbox

**Every agent pod has two layers: an always-mounted agent runtime, and an
optional toolbox that only adds tools (issue #102).** Before this, the
agent-tools toolbox was the only injected image, and it supplied the pieces
every pod needs to start: `tini` as PID 1, `su-exec` for the entrypoints'
root-to-agent-user drop, and `tmux`/`ttyd`/terminfo for the terminal. So the
toolbox couldn't be optional, and a user-built toolbox had to carry all of
that too, or the agent and its TTY stopped working. The Claude and Codex
CLIs now come from their agent definitions, independently of the toolbox.

The split:

| Layer | Image | Mounted | Provides |
|---|---|---|---|
| Agent runtime | `agents/agent-runtime`, fleet-wide (`GET`/`PUT /api/settings/harness-runtime-image`, seeded from `instanceDefaults.runtimeImage`) | Always, at `/opt/agent-runtime` | static `tini`; `su-exec`, `tmux`, `ttyd`, procps `ps` (wrapped, see below); terminfo; CA certificates |
| Toolbox | `agents/agent-tools` or any image with its layout, per instance (Harness catalog) | Only when `capabilities.toolbox` is enabled (default), at `/opt/agent-tools` | everything else: git, ssh, compilers, package managers, kubectl, helm, buildctl, crane, … |

Both are delivered the same way (`toolsDeliveryMode`): one copy init
container each, or one image volume each. The chart builds all of this in
shared helpers (`agenthive-instance.toolchainEnv`, `…Mounts`,
`…InitContainers`, `…Volumes`, `…tini` in `templates/_helpers.tpl`), used by
all six agent containers of the StatefulSet and the task Job, so they can't
drift apart.

`PATH` puts the runtime's `bin/` (and the agent's CLI directory) first, then
the toolbox, then the vendor image. `LD_LIBRARY_PATH`, `GIT_EXEC_PATH`,
`ICU_DATA` and the include paths point only into the toolbox, and are only
set when it's mounted. `TERMINFO_DIRS` lists the runtime's terminfo first.

**Library isolation.** Making the runtime always present isn't enough on its
own: if `tmux`/`ttyd` resolved their shared libraries through the pod-wide
`LD_LIBRARY_PATH`, a user-built toolbox with different library versions
could still break the terminal. So `bin/su-exec`, `bin/tmux`, `bin/ttyd` and
`bin/ps` are small wrappers that run the real binary through the runtime's
own musl loader with `--library-path` set to the runtime only. They find the
runtime relative to their own path, so they work under either mount
location. `tini` is the static build and needs no wrapper.

One exception, found on k8s03: libwebsockets (ttyd) `dlopen()`s its
event-loop plugin, `libwebsockets-evlib_uv.so`, and `--library-path` doesn't
cover that lookup ("lws_create_context: failed to load evlib_uv"). With our
toolbox mounted, the toolbox's `LD_LIBRARY_PATH` had been masking it. The
ttyd wrapper therefore sets `LD_LIBRARY_PATH` to the runtime's libraries,
after stashing the pod's own value in `AGENT_RUNTIME_OUTER_LDLP`. Every
wrapper restores that stashed value before it execs, so the `tmux` ttyd
spawns, and the agent's shell inside it, get the pod's `LD_LIBRARY_PATH`
back and never the runtime's.

The image build checks all of this. A `busybox:musl` stage with a
deliberately broken `LD_LIBRARY_PATH` runs every wrapper and serves a real
ttyd page, and the build fails if git or ssh end up in the runtime. A
second finding from k8s03: Codex CLI 0.169 records its app server's start
time with `ps -o lstart=`, which busybox `ps` doesn't support, so the
runtime ships procps.

**Toolbox off.** With `capabilities.toolbox` omitted or disabled, the agent can chat and edit
files in `/workspace`, nothing more. AgentHive rejects what can't work
without the toolbox, in the create pre-flight and on create and update:
repositories (git), an SSH credential, and every capability whose
`Capability.RequiresToolbox()` returns `true` (buildkitd, registry,
k8s-sandbox, browser). `RequiresToolbox` is a method on the `Capability`
interface itself, so every capability has to answer it (see AGENTS.md on
marker interfaces). The entrypoints' `git config` is guarded with
`command -v git`, since under `set -eu` it would otherwise end the container.
The stored field is inverted (`spec.toolboxDisabled`), so instances created
before it existed keep their toolbox with no migration. Claude and Codex
containers still have `node` and `npm`: they come from the vendor
`node:22-alpine` image, not the toolbox. This is a capability limit, not a
sandbox (see the [security reference](reference/security.md)).

**Upgrading.** An instance created before this keeps running as is. Its
next Edit re-renders it onto the two-layer layout: one more volume and init
container, a mutable pod-template change, so no StatefulSet recreation. It
shows *Restart pending* and switches on restart (agent StatefulSets use the
`OnDelete` update strategy, issue #56). Verified on k8s03 from an instance
created by v0.3.0.

Verified on k8s03 with claude, codex and opencode (with its terminal), in
both delivery modes, against three toolboxes: none, ours, and a throwaway
user-built one with the right layout but none of the runtime's pieces and
libraries from Alpine edge. Each TTY came up, the custom toolbox's own tools
ran, and `/proc/<pid>/environ` of the agent process ttyd spawned showed the
toolbox's `LD_LIBRARY_PATH` (or none), never the runtime's.

### Per-agent workload names

**Per-agent workload names (issue #38)** -- an instance's agent
workload is named `<agentType>-<NN>` (`opencode-01`, `claude-01`,
`codex-01`) instead of always `opencode`: the StatefulSet (so pod
`claude-01-0`, PVCs `config-claude-01-0`/`data-claude-01-0`), its
Service, Ingress/HTTPRoute, `<name>-server-auth` Secret, `app` label
and NetworkPolicy selector, `<name>-terminal` for opencode's optional
terminal, and `<name>-task` for a task-mode Job. One helper each side
-- the chart's `agenthive-instance.agentName` (`_helpers.tpl`, from
`agentInstance.index`) and Go's `agentWorkloadName`
(`internal/instances/workload.go`) -- with the index as a parameter, so
a future multi-agent hive can render `-02`, `-03` side by side. Go
resolves the name once at Create, stores it as `StoredSpec.WorkloadName`
and always passes it to the chart explicitly (`agentInstance.name`).
Instances created before this have no `WorkloadName` and keep the old
`opencode`/`opencode-server-auth`/`task-run` names: StatefulSet names
and the PVC names derived from them are immutable, and renaming would
orphan their config/data volumes. Container names (`opencode`/`agent`/
`task`) are unchanged.

### Session migration on workdir change (issue #99)

**Claude Code session migration when AGENT_WORKDIR changes.** Claude Code
scopes sessions by the current working directory: transcript files live
in `~/.claude/projects/<sanitized-cwd>/`, where the slug is the cwd with
all non-alphanumeric characters replaced with `-` (e.g., `/workspace` →
`-workspace`, `/workspace/myrepo` → `-workspace-myrepo`). When
`AGENT_WORKDIR` changes, the new cwd's project folder is empty and
`/resume` shows nothing. Repositories are create-only, so in practice that
happens on an upgrade from before v0.2.0 (when agents started in `/`) or
when a saved config is restored into an instance whose repository layout
gives a different workdir (the record file travels with the saved config,
so the next start migrates from the source instance's workdir).

The Claude definition’s `setup` script now runs a migration in the root phase
(before `su-exec`): it records the resolved `AGENT_WORKDIR` in
`~/.claude/.agenthive-last-workdir` on each start. On the next start, if
the current workdir differs from the recorded one, it moves session files
from the old project folder to the new one:

- `<id>.jsonl` transcript files (moved if not already in target);
- `<id>/` subdirectories with subagent transcripts (moved if not already in target);
- `memory/` directory (moved only if the target has none).

If a file exists in both the old and new folders, both are kept (logged).
The migration is idempotent: running it twice with the same workdir is a
no-op. For pre-v0.2.0 instances (where the workdir was `/`), the absence
of the record file is treated as a previous workdir of `/` (slug `-`).

opencode is unaffected (sessions are stored in a single SQLite database,
scoped by project, not cwd). Codex filters sessions by cwd at query time;
`codex resume --all` bypasses the filter (documented in the Codex skill
text). Task mode is unaffected (ephemeral sessions).

## Task mode

### One-shot task instances

**Task mode: an instance that runs a given instruction once, to
completion, instead of forever.** `mode: "task"` (`CreateRequest`/
`StoredSpec`, create-only) swaps the always-on StatefulSet for a
one-shot `batch/v1` Job (`templates/task-job.yaml`,
`backoffLimit: 0` -- same "a failure here is deterministic, retrying
just delays the real error" reasoning the pre-install clone Job already
uses) that invokes the agent's own non-interactive CLI form instead of
its server/TUI form: `opencode run "<instructions>" --auto`, `claude -p
"<instructions>" --dangerously-skip-permissions`. Both flags exist
specifically for "no human in the loop, already sandboxed" use --
confirmed against each CLI's own `--help`/docs before relying on them,
not guessed. The code-server and terminal capabilities, plus `ingressHost`, are rejected outright alongside `mode: "task"` -- none of
them mean anything for a Job with no human ever looking at it. The
`workspace` PVC (and `cloneRepo`, unchanged) work the same way
regardless of mode; `config`/`data` become plain `emptyDir`s instead of
PVCs for a task, since there's no "next session" of the same instance
to persist a cache for.

**Browser and headless browser in task mode (CDP-only, native sidecar).**
`capabilities.browser` and `capabilities.browser-headless` are allowed for tasks;
they are mutually exclusive — a create or update whose resulting spec has both
enabled is rejected with `400`. To switch, remove the other key from
`capabilities` in the same request. (The **dialog** deselects the other
automatically.) The browser runs as a
Kubernetes native sidecar (init container with `restartPolicy: Always`),
terminated when the Job ends. The agent accesses it via CDP at
`http://127.0.0.1:9222` inside the pod. No Service, Ingress, or HTTPRoute
is rendered for the browser in task mode. A startup probe on the sidecar
(TCP on port 9222) ensures CDP is listening before the main container
starts. This requires Kubernetes >= 1.29 (native sidecars, beta, GA in
1.33); on older clusters the `restartPolicy` field on an init container is
silently dropped, causing the Job to hang in `Init:0/N` forever. AgentHive
checks the server version at create time and rejects the combination with a
clear error naming the cluster version.

The **headless browser** uses a dedicated `agenthive-browser-headless` image
(CDP-only, no noVNC web UI). It provides a `browser-headless` skill
(`cdpshot.mjs`) for agents that only need to drive a browser programmatically.
For persistent agents, the headless browser hides the Browser tab and creates
no public URL. The full browser uses `agenthive-browser` (Chromium + noVNC)
and remains available for agents that need a visual desktop.

Watching a Job to completion needs something no HTTP request is still
around to do. The AgentInstance controller does it: it watches task Jobs,
and when one reaches a terminal state it captures the task pod's log
(size-capped to the most recent 64KB) into the ConfigMap
`agenthive-task-output-<id>` and records `taskStatus`/`taskCompletedAt`
in status. A Job's logs are gone once its pod or namespace is cleaned up,
so the result has to be captured once and kept. (This used to be
`TaskWatcher`, a 30-second poll; the Job watch captures it within a
second, issue #141.) New `Succeeded`/`Failed` phases; granting
`pods`/`pods/log` RBAC to read them closes this project's own
previously-listed "no log viewer" gap, for task-mode instances
specifically. The dashboard's "New instance" dialog gained a Mode toggle
(hiding the now-meaningless Exposure/code-server/terminal sections when
task is picked) and a "View output" page per task instance.

**Task workload readiness.** Before the task CLI starts, the entrypoint waits for enabled supporting workloads: buildkitd and the local registry. It logs `waiting for <workload>… (<seconds>s)` while probing and `<workload> ready after <seconds>s` on success. `task.readiness.timeoutSeconds` in the instance chart defaults to 300 seconds and applies to each wait. A timeout exits with code 42 for buildkitd or 43 for the registry; task result capture maps those exits to a workload-named `WorkloadMessage`, which is exposed as the failed task's `message`. Invalid timeout values warn and fall back to 300 seconds. Ordinary failures and reruns clear stale workload messages.

**Re-run (issue #194).** `POST /api/instances/{id}/rerun` starts a new run
of a finished task. The controller deletes the old Job and its pods, resets
the task status to `Running`, clears the captured output, and creates a new
Job. The `taskRun` counter in the spec increments on each re-run so the
controller can distinguish the new Job from a stale previous one and avoid
stale-result races. The annotation `agenthive.io/task-run` on the Job
carries the same counter value. The `taskStartedAt` and `taskCompletedAt`
timestamps are reset on re-run. A user may optionally send new task
instructions in the rerun request body; omitting them keeps the previous
instructions. The UI shows a **Re-run** button in the Output tab header for
finished tasks the current user may edit. The button hides while the task
runs.

A real failure caught a real bug in `Create`'s own error handling, not
just task mode's: a k8s-sandbox-enabled instance whose Helm install
later failed (a bad clone URL, in this case) left its sandbox namespace
behind with no Store record to ever notice it again -- `Delete`'s own
sandbox teardown is keyed off a Store record, which `Create` hadn't
written yet at the point of failure. Confirmed the hard way: exactly
this orphaned `<name>-sandbox`, which then blocked every retry of the
same instance name with "a namespace with that name already exists."
Fixed at the time with a `defer`-based rollback in `Create`. Today the
controller records the sandbox in `status.sandboxNamespace` as soon as it
exists, so it always has an owner, and an unfinished create starts over
from a clean namespace (see
[The AgentInstance controller](#the-agentinstance-controller)).
Verified live end to end for both agent types,
success and failure paths both: a real opencode task correctly
discovered `/workspace` was the only writable location (after two
failed attempts elsewhere) and reported `Succeeded` with the real
transcript captured; a real Claude task deliberately pointed at the
wrong credential name correctly reported `Failed` with the real auth
error captured, not a stuck `Running` state.

### Tasks on persistent agents

The persistent-agent task API runs detached, non-interactive agent commands
beside the interactive agent process. The task controller stores each request
in an owner-referenced ConfigMap, launches a runner script in a new process
group on the agent pod, and checks its process group and runner path.
An updated agent's runner reports after writing its exit code; AgentHive then
checks the run in the pod. It still checks report-capable runs once a minute
in case a report is lost, while agents without the new CLI command stay on
five-second checks. This lets task execution continue after the API request ends
without tying task lifetime to an HTTP connection. A task gets a private
directory below `/workspace/.agenthive/tasks/<id>`; the request is written
there with restrictive permissions, the runner writes its full log to
`out.log`, and the controller stores only the last 64 KiB as API output.

Tasks are dispatched FIFO, with at most 10 waiting requests. Instance status
contains the compact `activeTask` summary and the 20 newest task records;
request and output ConfigMaps are owner-referenced to the AgentInstance and
old output records are deleted when history rotates. The full log stays on the
agent's disk for that pod's lifetime. Owners can submit and monitor these
tasks from the admin UI as well as through the API.

The controller recognizes `Queued`, `Running`, `Succeeded`, `Failed`, and
`Cancelled`. It detects timeout, repository clone failure, missing runner
process, and replacement of the agent pod (reported as `the agent restarted
during the task`). Intentional Restart, Update with restart, Stop, and Delete
cancel active tasks. Restart and Update with restart keep queued requests
for the replacement agent. Stop and Delete cancel queued requests
as well. A regular edit or an Update without restart does not cancel active
work. The runner uses a process group so cancellation reaches its child agent
processes even when the CLI forks.

See the [persistent-agent task API](api/index.md) for its
request, response, authorization, and status details.

## Capabilities

For a user-facing overview of how the harness is assembled and what each
capability does, see [The configurable harness](concepts/harness.md).

### The capability registry

**Capability registry: optional add-ons (buildkitd, the k8s sandbox,
code-server, opencode's own terminal toggle) unified behind one
`Capability` interface + registry
(`internal/instances/capabilities.go`), mirroring `agents.go`'s own
`agentProfiles` registry.** Each of the four used to be wired by hand,
separately, through `CreateRequest`/`UpdateRequest`/`buildValues`/
validation -- adding a sixth meant touching all of those call sites
again. Each capability now owns its own `ApplyValues` (its slice of the
Helm values map) and `Validate` (any agentType-compatibility rule,
e.g. opencode's terminal toggle being rejected for every other agent
type) behind one shared loop; two small optional interfaces
(`SkillProvider` and the shared Pod Security computation) cover the two
capabilities that need more than that (a skill doc; buildkit's
namespace-PSS escalation) without forcing every capability to implement
methods it doesn't need. `capabilities.k8s-sandbox`'s genuinely bespoke
namespace/RBAC lifecycle (create-time-only naming, idempotent re-apply,
rollback-on-failure) deliberately stayed outside this abstraction --
forcing it in would have meant a leaky lowest-common-denominator shape
for the one capability that's actually unlike the other four.

The chart side of the same problem (three byte-identical
`*-skill-configmap.yaml` template files, one per skill-bearing
capability, each needing its own volume/volumeMount block duplicated
across *both* agent branches in `statefulset.yaml`) collapsed into one
`templates/skill-configmaps.yaml` plus one `range $name, $skill :=
.Values.skills` loop per mount site. Adding a seventh skill-bearing
capability with no new sidecar now needs zero new template files -- just
one `skills.<name>` entry in `values.yaml` and one new `Capability`
struct; a capability that *does* need a new sidecar (a brand-new
daemon, not just an env var + skill doc) still needs its own
Deployment/Service template, same as buildkitd/the registry today --
that part is inherent, not boilerplate this refactor was trying to
remove. Verified by creating a real instance with all three
skill-bearing capabilities enabled at once and confirming all three
`SKILL.md` files landed at the right paths with the right content, the
sandbox namespace/RBAC and the two sidecars all still provisioned
correctly, and that deleting the instance tore the sandbox namespace
down too -- not just that the chart rendered.

### AgentCapability CRD and extension definitions

**AgentCapability CRD (`agentcapabilities.agenthive.io`).** Extension
capabilities (k8s-awareness, code-server, k8s-sandbox, registry) are
defined as `AgentCapability` custom resources, seeded from embedded YAML
at startup (`internal/capabilityseeds/seeds/`). See
[docs/design/capabilities.md](design/capabilities.md) for the design
rationale and schema.

Each seeded built-in is re-created at every AgentHive startup. An
unmodified built-in is updated to the new release's version. If an admin
has edited it, the seed keeps their changes, and when the built-in itself
changed since then, it sets `newerBuiltInAvailable` (shown as **Newer
built-in available** with a diff in the Harness). The admin can
reset to the built-in with `POST /api/capabilities/{id}/reset`. To stop
offering a built-in, disable it with gating; deleting the CR is blocked
by the `agenthive.io/in-use` finalizer while any `AgentInstance`
references it, and a deleted built-in is re-created at the next start.

**`Valid` condition.** The `Validator` controller watches for spec
changes and writes a `Valid` condition on each CR. A valid definition
has `Valid=True`; an invalid one (bad schema, bad template, unsupported
field) is `Valid=False` with a `SchemaInvalid` reason and an error
message. An instance that references an invalid definition fails its
apply with the error.

**Update detection.** The instance fingerprint includes per-capability
definition hashes and fleet-settings hashes. When a built-in definition
changes, or an admin edits a definition or fleet settings, affected
instances show "Update available: capability <id> changed" (or
"fleet settings changed").

**Capability-namespace step in reconcile.** During `applyCreate` and
`applyUpdate`, the `stepCapabilityNamespaces` step ensures each
extension that declares a `namespace` block gets its dedicated namespace
(`hive-<id>-<shortName>`), with PSA labels, ResourceQuota, LimitRange,
and default-deny NetworkPolicy. It also tears down namespaces for
capabilities no longer in the spec, honoring the definition's delete
policy (`delete` or `retain`).

**`builtin://` charts.** An extension definition with a `namespace` block
can declare a chart in `spec.chart` (`oci: builtin://registry`,
`version`, templated `values`). `builtin://` charts are embedded in the
binary (today only the registry's); AgentHive installs one Helm release
per capability namespace during reconcile, with values rendered from the
fleet and per-instance settings, and validates the rendered manifests
first (namespaced kinds only, no DaemonSets, Ingress or HTTPRoutes, no
LoadBalancer/NodePort Services, everything in the capability namespace).
User-supplied OCI charts arrive with #192.

### web-share extension (#685)

**web-share** is a seeded extension (`internal/capabilityseeds/seeds/web-share.yaml`)
that needs no capability-specific Go: an rclone `serve http` sidecar mounts
the workspace read-only (`volumeMounts[].readOnly`, added to the extension
format for it) and serves `/workspace/public`, which an init container
creates. Its surface uses the generic extension-surface path: Service and
Ingress/HTTPRoute from `BuildSurfaceObjects`, the password from the
extension Secret (`surface-share-password`), and HTTP Basic auth with the
surface's `username`. The agent learns the URL from `{{ .surfaces.share.url }}`
(`AGENTHIVE_SHARE_URL`) and the skill.

Exposure was a choice between this direct host and proxying through
AgentHive (`/api/instances/<name>/...`, like the browser). Direct came
first: the content is agent-written HTML/JS, and serving it from
AgentHive's origin would let a page call the API with the viewer's
session. A generic proxied-surface flag (with `Content-Security-Policy:
sandbox`) for installs without a domain is the planned follow-up.

The same change made extension surfaces generic end to end, where they
had been code-server-only outside rendering: `external: true` without a
host gets `hive-<id>-<hostSuffix>.<domain>` on Create and when a surface
changes on Update (`fillExtensionSurfaceDefaultHosts`); the catalog keeps
every setting field (`password`, `hostSuffix` were dropped);
hostname gating covers every surface; `Instance.surfaceUrls` and
`InstancePasswords.surfaces` replace per-capability fields
(`codeServerUrl`/`codeServerPassword` stay for compatibility); and an
explicit `external: false` wins over a leftover host.

### code-server sidecar

**code-server sidecar (optional, opt-in).** A second container in the
same pod, sharing the `workspace` PVC with opencode, gives a human a real
VS Code UI on the exact files opencode is editing -- see
`charts/agenthive-instance/values.yaml`'s `codeServer` block. Off by
default (the code-server capability checkbox in the UI is unchecked), and can be
turned on or off on an existing instance like any other pod change
(Restart pending; the StatefulSet is OnDelete). Its own extensions and
settings live on a standalone PVC, `<release>-code-server-data`, not a
StatefulSet `volumeClaimTemplates` entry (issue #40): Kubernetes won't let
`volumeClaimTemplates` change after creation, so an entry that only
existed while code-server was on made the toggle fail on every existing
instance. The PVC is annotated `helm.sh/resource-policy: keep`, so turning
code-server off leaves it (turning it back on reuses it) and it goes away
with the namespace. Instances created before #40 keep their old
`code-server-data` template for good: before every Helm run
`Provisioner.codeServerDataInTemplate` checks the live StatefulSet and
sets `codeServer.persistence.inTemplate`, so the chart renders exactly
what's already there, with no stored flag or migration. Exposed via its
own hostname (`codeServerHost`), not a path under the main UI's host.

### buildkitd

**buildkitd support (optional, opt-in).** When `capabilities.buildkit` is
enabled,
AgentHive creates a separate namespace `hive-<id>-build` (PSA
`privileged`) with a buildkitd Deployment, Service, and cache PVC. The
agent namespace is *not* affected — buildkitd no longer runs alongside
the agent pod. The default isolation mode is **rootless**: buildkitd
runs as UID 1000, non-privileged, with no `hostPID` and no qemu-binfmt
init container. Seccomp and AppArmor are set to `Unconfined` (required
for rootless buildkitd syscalls), which is why the dedicated build
namespace carries PSA `privileged`.

**Cross-namespace access.** The agent reaches buildkitd over the
cross-namespace Service DNS name
(`<release>-buildkitd.hive-<id>-build.svc:1234`). Communication is
secured with mTLS: AgentHive generates a per-instance server
certificate (Secret `<release>-buildkit-tls` in the build namespace,
mounted as `buildkit-tls` in the buildkitd pod) and a client
certificate (Secret `<release>-buildkit-client-tls` in the agent
namespace, mounted as `buildkit-client-tls` in the agent pod).
The agent's `BUILDKIT_HOST` points at the build-namespace Service, and
`BUILDKIT_TLS_DIR` is set to the client certificate mount. A wrapper
script around `buildctl` (delivered as a ConfigMap) ensures the correct
TLS flags are always passed.

**NetworkPolicy.** The build namespace has its own NetworkPolicy
(`buildkitd-networkpolicy.yaml`) allowing ingress on `:1234` only from
pods in `hive-<id>` with the label
`agenthive.io/buildkit-client: "true"`. Sandbox workloads cannot reach
buildkitd: the NP's `namespaceSelector` targets `hive-<id>` only, and
the agent SA has no RBAC in `hive-<id>` to create pods with the required
label there.

**Isolation modes.** The admin configures the default isolation mode
per-fleet (Harness page). Options:
- **Rootless** (default): UID 1000, non-privileged, no `hostPID`. By
  default the pod uses user namespaces (`hostUsers: false`, requires
  Kubernetes >= 1.33 and runtime support): UID 0 inside a build
  container maps to a high UID range on the node via subuid/subgid
  ConfigMaps — it is *not* root on the node. `allowPrivilegeEscalation`
  is left unset (not `false`) because `no_new_privs` breaks `newuidmap`,
  which pod user namespaces require. The user namespace toggle can be
  disabled on the Harness page if the cluster doesn't support it.
- **Kata**: runs buildkitd inside a lightweight VM via a RuntimeClass.
  The container is `privileged: true` inside the VM, but the VM
  isolates it from the node. Requires a RuntimeClass on the cluster.
  Opt-in only.
- **Privileged** (escape hatch): full node access. Use only when
  rootless cannot handle a particular build.

**Registry credentials.** The `docker-config` Secret with registry
credentials is written into the build namespace by AgentHive at
provision time (`secrets.go:111`), so buildkitd can push to authenticated
registries.

**Skill and agent parity.** The `buildctl` client and the buildkitd skill
ConfigMap are delivered to every agent type through the same env var +
skill/doc pattern. `BUILDKIT_HOST` and `BUILDKIT_TLS_DIR` are set on all
agent branches of the StatefulSet. The skill
(`~/.config/opencode/skills/buildkitd` for opencode,
`~/.claude/skills/buildkitd` for Claude) teaches the agent how to use
`buildctl`. The `docker-config` registry-credentials Secret is mounted
into every agent container at `~/.docker`.

### Bundled container registry

**Bundled container registry (optional, opt-in, agent-agnostic,
extension-tier CR-based capability).** Defined as an `AgentCapability`
seed (`internal/capabilityseeds/seeds/registry.yaml`), the registry
provisions into a dedicated namespace `hive-<id>-registry` (PSA
`restricted`), with its own builtin chart (`builtin://registry`). The
agent gets `REGISTRY_HOST` (the Service's full DNS name,
`registry.hive-<id>-registry.svc:5000`) as an environment variable and
a `registry` skill explaining push/pull with `registry.insecure=true` /
`--insecure`. NetworkPolicy restricts port 5000 access to the agent's
own pods and the instance's buildkitd pod in `hive-<id>-build`. Fleet
settings (image, resources, label) are stored under
`capability.registry.*` keys, with automatic migration from the legacy
`harness.registry.*` keys on startup. The registry is enabled through `capabilities.registry`.
It's a default `buildctl` push target for when no other registry is
configured, independent of `capabilities.buildkit`, though only useful
alongside it in practice.

### Kubernetes sandbox namespace

**Kubernetes sandbox: scoped access to a separate namespace (optional,
opt-in, agent-agnostic from the start).** `capabilities.k8s-sandbox` grants
this instance's agent access to one separate namespace,
`hive-<id>-sandbox` (derived from the instance ID), reached over the
standard in-cluster API (no kubeconfig — the token is auto-mounted,
confirmed against a real cluster with both `kubectl` and a raw `curl`
fallback) — for deploying/testing manifests against a real cluster,
not a local kind/minikube. Several deliberate design choices here,
each raised and agreed on before building any of it:
- **A dedicated `agent-sa` ServiceAccount** (`templates/
  agent-serviceaccount.yaml`), wired onto just the agent container via
  `serviceAccountName` -- not this namespace's generic `default` SA.
  The pod has `automountServiceAccountToken: false`; the post-renderer
  adds an explicit projected volume mounted only on the `agent`
  container when k8s-sandbox (or another extension needing the token) is
  enabled. Sidecars never receive the token.
- **Scoped `agenthive-sandbox` ClusterRole** — the agent gets the
  `agenthive-sandbox` ClusterRole (NOT `admin`), bound via
  `agent-sa-sandbox` RoleBinding in `hive-<id>-sandbox`. This scoped
  role allows creating workloads, ConfigMaps, Secrets, Services
  (ClusterIP only), PVCs, and related resources — but explicitly
  excludes `bind` and `escalate` on ClusterRoles, and restricts
  Services to ClusterIP only. The old `agent-sa-admin` binding is
  deleted on reconcile.
- **PSA `restricted` by default, configurable to `baseline`.** The
  sandbox namespace defaults to Pod Security Standard `restricted`
  enforcement. Admins can configure it to `baseline` through Settings
  when workloads need to run as root (for example, container images
  that require root privileges at startup).
- **A fleet-wide, Settings-configurable ResourceQuota**
  (`AgentSettingsStore.GetK8sSandboxSettings`/`SetK8sSandboxSettings`,
  same `agent-settings` ConfigMap) on every sandbox namespace -- without
  one, this feature would be a trivial way to dodge the quota every
  instance's own namespace already enforces. Unlike `StorageClassName`,
  a quota change in Settings isn't snapshotted at creation: it re-
  applies to an already-enabled sandbox on that instance's next Update,
  since a ResourceQuota object itself isn't immutable the way
  `volumeClaimTemplates` is.
- **Derived name, never adopted unless it's this instance's own.** The
  name is always `hive-<id>-sandbox`; a request that sets
  `k8sSandboxNamespace` to anything else is rejected. `ensureK8sSandbox`
  409s (`ErrSandboxNamespaceExists`) if that namespace exists without
  this instance's `agenthive.io/instance-id` label, rather than granting
  access over something AgentHive doesn't own. One left behind by this
  same instance (disabled with auto-delete off, then re-enabled) carries
  the label and is reused. Re-enabling right after a disable with
  auto-delete on finds the old one still Terminating; `ensureK8sSandbox`
  waits for it to go (up to two minutes, then 409
  `ErrSandboxNamespaceTerminating`).
- **The Kubernetes RBAC "escalation" check** requires AgentHive's
  ClusterRole to hold `bind` on `clusterroles` scoped to
  `resourceNames: ["agenthive-sandbox"]` — this satisfies the API
  server's check when creating a RoleBinding to the `agenthive-sandbox`
  ClusterRole. The `bind` is deliberately narrow, not the broader
  `escalate` verb some guides reach for instead.

Verified live end to end, not just rendered chart/RBAC YAML: created a
real Claude instance with this enabled, confirmed the RoleBinding/
quota/PSS labels landed, then from inside the agent container ran
`kubectl run` in the sandbox namespace (succeeded) and `kubectl get
pods -n default` / `-n <its own instance namespace>` (both correctly
Forbidden). That first real `kubectl run` also caught a real gap this
review hadn't: a ResourceQuota alone makes Kubernetes require every Pod
to declare cpu/memory requests/limits explicitly, which a plain
`kubectl run` with no `--requests`/`--limits` doesn't do -- fixed by
also applying a LimitRange with default values (same ones this
instance's own namespace already uses) alongside the ResourceQuota,
then re-verified the same `kubectl run` succeeded. Deleting that same
test instance caught a second real gap: the ClusterRole's new
`serviceaccounts` grant only had `get`/`create`/`update`, not
`delete` -- Helm's own uninstall tries to delete `agent-sa` as part of
tearing down the release, and 403'd on exactly that. Added `delete`
and re-verified the instance (and its sandbox namespace) deleted
cleanly.

### Namespace layout

Each instance can span several namespaces:

| Namespace | PSA | Contents |
|---|---|---|
| `hive-<id>` | `restricted` | Agent pod (StatefulSet or Job), sidecars (browser, code-server), init containers |
| `hive-<id>-build` | `privileged` | buildkitd Deployment + Service + cache PVC (only when `capabilities.buildkit` is enabled) |
| `hive-<id>-sandbox` | `restricted` (default, configurable to `baseline`) | Agent-deployed workloads via k8s-sandbox capability (only when `capabilities.k8s-sandbox` is enabled) |
| `hive-<id>-registry` | `restricted` | Container registry Deployment + Service + PVC (when the registry capability is on) |
| `hive-<id>-<cap>` | definition's `podSecurity` (≤ `baseline`) | Capability namespace for extensions with a `namespace` block |

The browser sidecar (full or headless) runs under `restricted` PSA and no
longer lowers the agent namespace. Buildkitd no longer affects the agent
namespace — it always runs in `hive-<id>-build` with PSA `privileged`,
regardless of isolation mode. The registry now lives in its own
`hive-<id>-registry` namespace (PSA `restricted`), not in the agent
namespace.

### ttyd terminal for opencode

**Optional ttyd terminal for opencode too, toggleable per instance
(`opencodeTerminal.enabled`).** Claude's branch has always exposed a
ttyd+tmux terminal as its *only* UI, since Claude Code has no bundled
web server. opencode already has its own native web UI, but the exact
same ttyd/tmux binaries are sitting in the `agent-tools` toolbox either
way (both agent types get the identical init-container copy) -- so
adding a terminal for opencode too needed no new image, no second
container, nothing beyond wiring up a background process. When
`opencodeTerminal.enabled` is set, the generic entrypoint starts
`ttyd --writable -p 7681 ... tmux new-session -A -s agent opencode`
(the bare TUI, not the `opencode serve` web server) before `exec`ing into the actual web
server -- backgrounded, not another `exec`, specifically so the web
server stays this script's real foreground process and the chart's
existing readiness/liveness probes (TCP-only, checking the `http` port)
keep meaning exactly what they always have. The orphaned ttyd ends up
reparented to `tini` (PID 1) on the final `exec`, which reaps it like
any other child -- the same reason `tini` was already in the picture.
Exposed via a dedicated `opencode-terminal` Service/Ingress/HTTPRoute
(own hostname, same split as `codeServerIngress`/`codeServerHttpRoute`),
not a second port on the main Service, since a raw interactive terminal
is a materially bigger blast radius than opencode's own web UI and is
worth being able to turn on/off or restrict independently. Reuses the
instance's existing `TTYD_CREDENTIAL` (same password as the main UI) --
no separate password field, unlike code-server's own. The chart fails
to render (rather than silently no-op) if this is set for
`agentType: claude`, which already runs its terminal unconditionally as
the pod's only UI; AgentHive's `Provisioner.Create`/`Update` reject
the same combination before Helm is even invoked, for a cleaner API
error. Verified live: a real opencode instance with this enabled came
up with both `opencode serve --port 4096` (uid 1000) and
`ttyd ... tmux new-session -A -s agent opencode` (same uid) running
side by side, both Services independently reachable, each enforcing
its own Basic-auth credential correctly (401 without, 200 with) --
confirming the two UIs genuinely coexist rather than one clobbering the
other.

## Workspace, repositories and saved configs

### One-time repository clone

**One-time repo clone (optional, create-only).** Setting `repos`
(`[{url, ref}]`, SSH URLs only -- issue #22) on `CreateRequest`
git-clones those repos into `workspace` once. A single repo lands in
`/workspace` itself unless `cloneIntoSubdir` is set; two or more each
land in `/workspace/<repo-name>`. An SSH credential is required and is
used for every repo. The legacy single `repoUrl`/`repoRef` pair is still
accepted and folded into `repos`. Saved repositories for the UI's picker
live at `GET/POST/PUT/DELETE /api/repositories`. Cloning runs via
`charts/agenthive-instance/templates/
clone-job.yaml` -- a Helm **pre-install hook** Job, not an initContainer:
an initContainer re-runs on every pod restart/reschedule (wrong for
"only once, ever"), where a pre-install hook is tied to the Helm install
lifecycle event itself and simply never fires again on a later
`helm upgrade` -- exactly the "one-time, at creation only" semantics
asked for, with no idempotency-guard code needed to fake it. There's
deliberately no `UpdateRequest` equivalent (the field doesn't exist
there at all) and no way to re-trigger or undo it short of recreating
the instance -- the UI hides the whole section once you're editing
rather than show inputs that would silently do nothing.

Making a pre-install hook actually work against a StatefulSet's
ReadWriteOnce `workspace` volume took two real fixes, both caught by
actually creating a test instance and clone-of a real public repo
(`github.com/octocat/Hello-World`), not by reading the rendered YAML:
(1) `workspace` has to become a **standalone PVC** when `cloneRepo` is
used, instead of the normal StatefulSet `volumeClaimTemplate` -- the
clone Job has to mount it *before* the StatefulSet's own pod ever
exists, since most CSI drivers refuse two pods mounting the same RWO
volume at once, and a volumeClaimTemplate-provisioned PVC doesn't even
exist until the StatefulSet itself does. (2) that standalone PVC then
had to become a pre-install hook **itself** (`hook-weight: "-5"`,
ordered before the Job's default `"0"`) -- Helm only creates *plain*
(non-hook) resources after every pre-install hook has already run, so a
plain PVC would still not exist yet when the Job tried to mount it, the
same chicken-and-egg problem one level up. `buildValues` sends
`cloneRepo.enabled`/`url`/`ref` from the stored spec on every Install
*and* Upgrade call (not just the original Create) specifically so a
later edit's `helm upgrade` keeps rendering `workspace` the same way --
otherwise Helm would see the StatefulSet's `volumeClaimTemplates` shape
change mid-lifetime and reject it as the same kind of immutable-field
violation documented for `codeServer.enabled` above. Also needed:
`install.Timeout`/`upgrade.Timeout` (previously `0`, meaning
unbounded) set to 5 minutes in `internal/helmutil/installer.go` --
Helm waits for pre-install hook Jobs synchronously regardless of the
unrelated `Wait` flag, so a stuck clone (bad URL, hung auth, unreachable
host) would otherwise hang the whole `Create` HTTP request forever.

A later, independent round of fleet-wide `StorageClass` changes (NFS
for the fleet's original default, switched to a block/iSCSI CSI driver
afterward) surfaced a chain of five more bugs in this same Job, none of
which NFS's own more-permissive defaults had ever exercised: (1) the
skip-check (`ls -A` non-empty) treated a freshly-formatted block
volume's own `lost+found` entry as "already cloned" and silently
skipped the real clone -- exiting `0` either way, so Helm's own
`hook-succeeded` cleanup made it look like it had worked; fixed by
checking for `/workspace/.git` specifically. (2) The Job had no `git`
at all once the *vendor* image became the real default (it bypasses
the entrypoint, and the old custom image's baked-in `git` was the only
reason this had ever worked) -- fixed by adding the same
`agent-tools-copy` initContainer the main container already uses. (3)
That initContainer's own `cp -a` then failed to preserve root ownership
under the Job's pod-level `runAsUser/runAsGroup: 1000` -- fixed with a
per-container `securityContext` override back to uid/gid `0`, same as
the main container's own init container has no such override at all.
(4) `git clone` itself refuses a non-empty target directory -- even
just `lost+found` -- so cloning straight into `/workspace` still failed;
fixed by cloning into a scratch directory first, then `cp -a`-ing its
contents (including `.git`) up into `/workspace`. (5) That `cp -a` then
hit `Permission denied`, because the Job's pod had no `fsGroup` --
NFS's own permissive root-directory defaults had been masking this the
whole time; fixed by adding `fsGroup: 1000`, the same reasoning the
main StatefulSet's own pod-level `fsGroup` already documents. Each of
the five was found and fixed one at a time against a real disposable
instance on the actual block/iSCSI StorageClass (a small public repo,
to stay independent of any SSH/credential setup), not inferred from
reading the YAML -- confirmed at the end with a real `git log`/`cat`
inside a freshly cloned workspace, not just "the Job reached
Completed."

### User state that survives restarts (issue #179)

Each agent's config directory is a PVC on persistent instances
(`~/.config/opencode`, `~/.claude`, `~/.codex`); the rest of `$HOME` is
the container's overlay and is lost on restart. Two pieces of user state
used to live outside it:

- **Global git config.** Every agent container gets `GIT_CONFIG_GLOBAL`
  pointing at a `.gitconfig` inside its config directory: opencode uses
  `/home/opencode/.config/opencode/.gitconfig`, Claude uses
  `/home/claude/.claude/.gitconfig`, and Codex uses
  `/home/codex/.codex/.gitconfig`. It's a container env var, not an
  entrypoint `export`, so `kubectl exec`, the AgentHive shell and ttyd
  sessions all see the same file. These paths are on the config PVC for
  persistent instances, so user git settings survive pod restarts. In task
  mode the same path is on the task's `emptyDir`, so settings last for the
  task's lifetime only. Each entrypoint checks
  `git config --global --get-all safe.directory` for `*` before adding it;
  this guard avoids duplicate entries because `git config --add` is not
  idempotent and the persistent `.gitconfig` survives restarts.
- **Codex user skills.** Codex discovers user skills in
  `~/.agents/skills` (and in the deprecated `$CODEX_HOME/skills`, which
  resolves to `~/.codex/skills` here). On persistent Codex instances the
  config PVC is mounted a second time at `/home/codex/.agents/skills`
  (`subPath: agents-skills`), and the entrypoint `chown`s that directory,
  which kubelet creates as root. opencode's and Claude's skill directories
  already sit inside their config PVCs.

AgentHive's own skills are read-only ConfigMap mounts nested inside
these writable directories. A user skill with the same name as an
enabled AgentHive skill is hidden while the AgentHive mount exists.
Disabling an AgentHive skill leaves its empty mountpoint directory on
the PVC; that's harmless and isn't cleaned up. Saved config archives include
`.gitconfig` and, for Codex, `agents-skills/`: both live in the config PVC
that is mounted at the agent's config home (`agents-skills/` is the PVC
directory that is mounted a second time at `~/.agents/skills`, so in the
config home it appears as `~/.codex/agents-skills`). Restoring a Codex
config therefore brings its user-created skills back too.

### Saving and restoring agent config

The **Save config** action snapshots a running persistent instance's config
directory into AgentHive's saved-configs PVC. Claude Code, Codex and pi
snapshots include login and session history. OpenCode snapshots contain
config files only; OpenCode login and session history are not included. Restoring is
available at creation for persistent and task-mode instances of the same
agent type. The create request identifies a snapshot with
`restoreConfigFromId`. For task mode, the config PVC is retained across
reruns and the snapshot is restored only when that PVC is first created.

Restore precedence follows each agent's config layering: Codex's restored
`~/.codex/config.toml` overrides the instance's generated model/provider
settings; Claude's attached `ANTHROPIC_API_KEY` overrides the restored login.
For OpenCode, a saved `opencode.json` on the config PVC takes precedence over
the seed staged at startup; when the file is absent or empty, the seed is
copied into place. Other configuration sources may affect effective values;
precedence can vary with OpenCode version and configuration.
Claude Code, Codex and pi saved login state can be stale if it expires or is
rotated after the snapshot. OpenCode snapshots restore provider configuration only;
tasks still need the provider's required environment credential or another
supported noninteractive authentication method.
Admins can restore any user's snapshot by ID. Deprecated name lookup remains
scoped to the caller's own and unowned configs; the create dialog shows owners
to admins. A cross-user restore logs `saved-config: admin <actor> restored
"<config-name>" (id <config-id>, owner <owner>) into instance
<instance-name>`; config contents are not logged.

The tar excludes combine the agent profile's `ConfigSaveExcludes` (disposable
vendor data such as caches) with excludes derived from the target container's
live `volumeMounts`. Mounts nested below that agent's config home are excluded,
so fleet-managed skill ConfigMaps and any active subPath overlays are not
copied into the snapshot. Reading the live mounts means an overlay is excluded
only when it is actually present in that pod. The `opencode.jsonc` file is
not excluded from saves, so existing saved archives and restored configs may
contain `opencode.jsonc` that overrides the staged seed at runtime.
Operators who need to inspect for overrides can run `opencode debug config`
from a terminal in the opencode container in versions that support it — treat
its output as sensitive, since it may contain credentials or API keys — to see
the effective configuration values. The exact precedence can vary with
OpenCode version and which configuration sources are present. Before
intentionally editing user configuration, preserve a backup of the affected
file. To reconcile a conflicting `opencode.jsonc`, an operator can inspect the
file via the saved config's Access files feature, delete or edit it in the
instance's config directory, and save a new snapshot (the save captures the
current state of the instance, not an update to an existing archive). Note
that workspace-level `.opencode` directories are not part of saved configs and
cannot be managed through the save/restore flow.

### Editing a saved config ("Access files")

**"Access files" on a saved config (issue #25)** -- the same exec
WebSocket bridge (`serveExecWebSocket`), pointed at a short-lived
helper pod instead of an instance. A saved config is a tarball on
AgentHive's own RWO PVC, not a volume another pod can mount, so
`internal/instances/configeditor.go` streams it into a
`config-editor-<name>` pod in AgentHive's own namespace (tools image,
uid 1000, no service-account token, no capabilities, a deny-all
`NetworkPolicy`, `activeDeadlineSeconds` 1h), extracted into an
`emptyDir`. **Save changes** re-tars it over the same saved config
(`SavedConfigStore.Overwrite`); **Save as…** writes a new one;
**Discard** just deletes the pod. One session per saved config: opening
it again reattaches; Delete returns 409 while one is open; a session
with no terminal attached for 5 minutes is reaped, and AgentHive deletes
leftover editor pods on startup. vim/less come from agent-tools'
apk root (v0.1.4+), with `TERMINFO_DIRS`/`VIMRUNTIME` pointed at the
prefixed paths. No endpoint returns file contents -- the terminal is the
only way in, since these tarballs hold login tokens.

## LLM providers

### An LLM gateway as a pre-configured provider

**An LLM gateway (LiteLLM, or any OpenAI-compatible proxy) as a
pre-configured provider.** `llmBaseUrl`/`llmModels` on `CreateRequest`
generate the initial `provider.llm` block of opencode.json server-side
(`seedOpencodeConfig` in
`internal/instances/opencode_config.go`) -- the
`@ai-sdk/openai-compatible` shape documented at
<https://opencode.ai/docs/providers/> and in LiteLLM's own opencode
integration guide, cross-checked against both rather than
reconstructed from memory, since getting this schema wrong would mean
shipping an instance that *looks* configured but silently can't reach
its model. This is injected into (not a replacement for) whatever the
admin also wrote in the free-form `opencode.json` editor: AgentHive
parses that as JSON, merges the generated block into the admin's own
`provider.llm`, and stores the resulting seed -- every other top-level key (agents,
instructions, other providers) the admin wrote survives untouched.
During that merge, AgentHive sets `npm`, `name`, `options.baseURL`,
`options.apiKey` and the set of model IDs (exactly `llmModels`); per-model
settings under `models.<id>` and any other keys the admin adds there
survive too. A model not in `llmModels` is dropped rather than kept.
The merge runs once at creation; OpenCode's seed and LLM values are
immutable through Update. Owners edit the live file in the agent's TTY.
The API returns the stored seed as `opencodeConfigJson`; it no longer
returns separate effective-config or regenerated-key fields.
The generated config always references the API key as
`{env:LLM_API_KEY}` (opencode's own env-var-substitution syntax);
there's deliberately no dedicated `LLMAPIKey` field or secret path
for it -- the admin attaches an env credential literally named
`LLM_API_KEY` through the *existing* credentials-library
mechanism (`EnvCredentialNames`) instead of AgentHive growing a
second, parallel way to get one more secret into the container.
There's deliberately no separate "enabled" flag either -- `codeServer`/
`buildkit` have one because they gate real infrastructure (containers,
PVCs, a namespace's Pod Security level) where a standing on/off switch
independent of other fields earns its keep; this is just config
content, where a separate checkbox was a pure footgun. Confirmed
against a real instance: an admin filled in `llmBaseUrl`/
`llmModels` through the UI but left the (then-existing) enabled
checkbox unchecked, and got no `opencode.json` at all with no obvious
reason why. A non-empty `llmBaseUrl` is now both necessary and
sufficient.

### Platform-level LLM endpoints

**Platform-level LLM gateway endpoints (Settings), selectable in the agent
form, available to OpenCode, Claude Code, and Codex.** Previously
`llmBaseUrl`/`llmModels` were the *only* way to configure this --
typed by hand, per instance, every time. `AgentSettingsStore.
GetLLMEndpoints`/`SetLLMEndpoints` now let an admin pre-register
named endpoints (`name`/`baseUrl`/`models`) once in Settings, stored as
one JSON-encoded array under a single key in the existing
`agent-settings` ConfigMap -- unlike every other key there (one flat
scalar per setting), this is genuinely list-shaped, admin-managed data,
so a JSON blob was the natural fit rather than inventing a flat-key
scheme for an arbitrary-length list. `PUT /api/settings/llm-
endpoints` always replaces the whole set (same full-replace convention
as the k8s-sandbox settings) and validates each entry (name and base URL
required, no duplicate names) before writing anything -- a bad entry
4xxs the whole call rather than partially saving.

The agent form's "LLM provider" section gets an
"Endpoint" dropdown (only shown once at least one is configured) that
auto-fills the existing Base URL/Models fields -- same auto-fill-then-
stays-editable convention the Image fields already use for agent
defaults. There's deliberately no new field on `StoredSpec` recording
*which* endpoint was picked: `llmBaseUrl`/`llmModels` are the
complete, standalone result once copied, so editing or deleting a saved
endpoint later never retroactively changes an instance that already
copied its values.

For OpenCode, endpoint and model values are create-time settings; its Edit
dialog shows them read-only. Claude Code, Codex and pi retain their existing
editable LLM settings. This also extended the feature to Claude Code for the first time
(previously opencode-only, gated by `SupportsOpencodeConfig`/
`showOpencodeOnly` in the UI) -- following the same "every service
should reach every agent type" principle as buildkitd/registry/
k8s-sandbox above. opencode's branch is unchanged (still the generated
`provider.llm` block in opencode.json); Claude's branch reads a new
agent-type-agnostic `llm` values block directly, setting
`ANTHROPIC_BASE_URL` (Claude Code's own env var, no config file
involved) and, from `llmModels[0]`, `ANTHROPIC_MODEL` -- Claude Code
has no multi-model provider list the way opencode's config does, so only
the first configured model means anything to it. The API key env var
name still differs by agent type (`LLM_API_KEY` for opencode and Codex
vs. `ANTHROPIC_API_KEY` for Claude, the same one it already uses to call
the real Anthropic API directly) -- deliberately not unified, since the
admin still attaches the matching env credential by hand either way;
unifying it would have meant teaching one side a second env var for no
real benefit. Verified live
against a real cluster, not just rendered chart YAML: saved two test
endpoints through the API, created a real Claude instance with one's
values, and confirmed `ANTHROPIC_BASE_URL`/`ANTHROPIC_MODEL` were both
set correctly from inside the running container before cleaning up.

### `llmSetDefault`

**`llmSetDefault`: make the configured gateway model opencode's
actual starting model, not just an available one (create-only).** Until
this, `llmBaseUrl`/`llmModels` made the provider *available* in
opencode.json, but a brand-new session still started on whatever
opencode's own default was -- the admin had to pick the gateway model
by hand at least once. The checkbox sets opencode.json's top-level
`model` key to `llm/<first configured model>` in
`seedOpencodeConfig`, opencode's own mechanism for which
provider/model a session actually starts with. Create-only by product
decision (there's no `UpdateRequest` field for it at all, unlike most
other toggles here) -- same reasoning as `agentType`/`cloneRepo`: once
the instance exists, there's no later request that could make this
retroactively change what a session already started with.

### Generic names instead of "LiteLLM" (issue #5)

**Every LiteLLM-specific name became a generic LLM gateway one.** The
feature never depended on LiteLLM itself -- Claude gets Anthropic's own
`ANTHROPIC_BASE_URL`, opencode a standard `@ai-sdk/openai-compatible`
provider, Codex a standard `model_providers` block -- but the fields,
route, settings key, chart values, generated provider ids and env var
all said "litellm". Rather than only relabel the UI (zero risk, but
leaving the code naming something it doesn't actually require), the
rename went all the way: `llmBaseUrl`/`llmModels`/`llmSetDefault`,
`/api/settings/llm-endpoints`, the `llm.endpoints` settings key, the
instance chart's `llm:` values block, `provider.llm` in opencode.json,
`model_providers.llm` in Codex's config.toml, and `LLM_API_KEY`.

Existing data keeps working without a manual migration, the same way
`legacyHarnessToolImagesKey` is handled: the old JSON field names are
still decoded (`internal/instances/llm_legacy.go`; a new-name field wins
if both are present) and store records switch to the new names on their
next save; `GetLLMEndpoints` adopts `litellm.endpoints` once if
`llm.endpoints` is unset, leaving the old key in place so a rollback
still finds its data; and the old route stays registered as an alias.
The one-time OpenCode seed migration applies the legacy merge to existing
stored configs, including dropping a stale `provider.litellm` and
repointing a `litellm/<model>` default when a gateway is configured. The
one change that can't be migrated automatically is
the env var: an admin's `LITELLM_API_KEY` credential has to be renamed
to `LLM_API_KEY`, which the release's upgrade notes say.

## Networking and access

### Egress proxy setting and pod switch

The fleet network-policy setting stores `egressProxyMode` (`off`, `optional`,
`default`, or `required`) in the AgentSettings ConfigMap. Each AgentInstance
spec stores the optional owner preference and its `noProxy` entries. The
controller writes the applied proxy value to AgentInstance status, which
describes the current pod. Ordinary edits and fleet mode changes update the
desired spec without changing a running pod; create, start, restart, update
with restart, and a new task run render the effective value before replacing
the pod. A process-only restart does not change it.

When replacing a pod, the provisioner renders the chart with the target proxy
state, stores the applied value, applies the egress policies, and then
replaces the pod. A chart-render failure leaves the applied value and policies
unchanged. A policy failure leaves the old pod in place and returns the error.
If an applied proxy is missing or not ready, status explains that direct
egress remains blocked; AgentHive does not silently render an unproxied
agent. The egress mode itself lives in the generic settings ConfigMap, so the
existing settings backup and restore flow preserves it.

Agent proxy variables are supplied by the chart after custom environment
values, so AgentHive's values win. The create and update preflight reports
managed variable names without reading or returning their values. Direct
Internet presets are classified with the network diagram's shared preset
classifier: Required mode rejects new selections, while existing selections
remain stored and are omitted from effective policy application. Default
preset selection filters them for proxied agents.

### In-cluster HTTPS certificate lifecycle

When enabled, the AgentHive chart exposes Kubernetes Service port `443` to container
port `8443`. AgentHive creates a 10-year CA with DNS name constraints for the
`agenthive.<namespace>.svc` name and
`agenthive.<namespace>.svc.<clusterDomain>`, and stores its CA key and the
serving key/certificate in the control-plane Kubernetes Secret
`agenthive-internal-tls`. The serving certificate is valid for one year. The
leader checks it every five minutes and renews it 30 days before expiry;
renewal updates the Kubernetes Secret without a pod restart.

The public CA certificate is copied into the `agenthive-ca` Kubernetes ConfigMap in each
agent namespace and mounted into agent workloads as
`/etc/agenthive/ca/ca.crt`, with `AGENTHIVE_CA_FILE` pointing to it. Internal
TLS can be disabled with `tls.internal.enabled`; this removes the HTTPS
listener and CA publication.

### HTTPRoute or Ingress for instances

**Instance exposure uses HTTPRoute, not classic Ingress**, whenever
`ProvisionerConfig.GatewayParentRefs` is configured (the agenthive
chart's `instanceDefaults.gatewayParentRefs`). `buildValues` in
`internal/instances/provisioner.go` explicitly toggles `ingress.enabled`
off whenever it sets `httpRoute.enabled` on, since the chart's own
`ingress.enabled` defaults to `true` (meant for a standalone
`helm install`, no AgentHive involved) and would otherwise collide
with httpRoute. The chart still supports plain `ingress.enabled=true` as
a fallback when `GatewayParentRefs` is left empty.

### Routing settings

**Settings: Routing -- HTTPRoute vs Ingress for every agent URL (#19).**
One fleet-wide `RoutingSettings` (`global.routing` JSON key in the same
`agent-settings` ConfigMap; `GET/PUT /api/settings/routing`) picks the
route type for the main UI and every capability host (code-server,
browser, opencode terminal), plus Gateway `parentRefs` (HTTPRoute) or
`ingressClassName` (Ingress), plus extra labels/annotations on every
route. All route values go through one helper
(`internal/instances/routing.go`'s `routeValues.apply`), which always
sets both the Ingress and HTTPRoute keys explicitly, so a new capability
can't skip the setting. Ingress annotations merge with the chart
defaults (cert-manager issuer, nginx timeouts), and a key you set
overrides that default. Validated on save (e.g. HTTPRoute with no
parentRefs is a 400). With nothing saved, `ProvisionerConfig.
GatewayParentRefs` still applies, so upgrades don't change existing
deployments. A saved change reaches an existing instance on its next
Update, which swaps HTTPRoutes for Ingresses (or back) cleanly.
Verified live on k8s-03 in both modes, including swaps in both directions.

### Default domain

**Settings: fleet-wide default domain, used for default hostnames.**
One admin-set `domain` (`AgentSettingsStore.GetDomain`/`SetDomain`, same
`agent-settings` ConfigMap, a flat key). Since v0.3.0 the **server**
assigns default hostnames from it (`applyCreateHosts`), because they're
built from the instance ID, which only exists once `Create` runs:
`hive-<id>-ui.<domain>` for opencode's own web UI, `hive-<id>-tty.<domain>`
for a terminal (Claude's and Codex's main UI, opencode's optional
terminal), `hive-<id>-browser.<domain>` and `hive-<id>-code.<domain>` for
the browser and code-server, the last three only when that capability is
on. The create request's host fields are tri-state: omitted means the
default, `""` means no hostname, any other value is used as-is. Turning a
capability on later in Edit with no host also gets its default. Task-mode
instances get none. No default domain set means no defaults.

The create dialog shows the default as a preview (`hive-<id>-ui.example.com`,
ID filled in on create) and leaves the field out of the request unless
the user edits it; "Use default" undoes an edit. Defaults of different
instances never collide; overrides still can (#106). Before v0.3.0 this was
a client-side suggestion built from the instance name
(`<name>-ui`/`<name>-tui`).

### Embedded terminal

**Embedded terminal: Claude instances open inside the dashboard, no
separate URL/login needed.** The sidebar's "Agents" entry now lists
every deployed instance underneath it; clicking one opens its own ttyd
terminal in an `<iframe>`, right in the main panel, instead of sending
the admin to a separate public Ingress/HTTPRoute URL. Originally scoped
to Claude only; `instances.ResolveTerminalTarget` now also routes Codex
instances the same way (ttyd is its only UI too -- see [Codex CLI, the third agent
type](#codex-cli-the-third-agent-type)), and opencode instances when their own
`opencodeTerminal.enabled` toggle is on. Still 400s
(`instances.ErrNoTerminal`) for a plain opencode instance with that
toggle off -- opencode's own web UI is a full app, not a terminal, a
different kind of embed than this one. See [Raw container shell](#raw-container-shell)
below for the separate, always-available (no toggle, no agentType
restriction) way to get a real shell instead of this agent-specific
terminal.

`internal/apiserver/terminal.go` reverse-proxies (`httputil.
ReverseProxy`, which has handled WebSocket upgrades transparently since
Go 1.12 -- no extra WS library needed) straight to the instance's
existing `opencode` Service/port 80/ttyd, in its own namespace, and
injects the `Authorization: Basic ...` header itself from the password
AgentHive already generated (`instances.ResolveTerminalTarget`) --
the admin never sees or re-enters ttyd's own basic-auth prompt going
through this path. No chart change, and no `--base-path` flag on ttyd,
despite being served from a sub-path (`/api/instances/{name}/terminal/`,
not `/`): confirmed against a real `ttyd` binary before writing any of
this that its bundled client computes its token/websocket URLs from the
*browser's* `window.location.pathname`, not a server-side base-path
setting, so simply forwarding the request with that prefix stripped
(ttyd keeps thinking it's served at `/`, same as it always has for the
existing direct-URL path) is sufficient -- both access paths work
side by side against the exact same running ttyd process, unmodified.
Verified live end to end on a real Claude instance, not just locally
against a bare `ttyd` container: the proxied index page, `/token`
(returning a real, non-empty token -- proof the injected Basic auth
actually took effect upstream), and a WebSocket upgrade all succeeded
through the proxy with zero client-supplied credentials, while a direct
unauthenticated request to the same Service still correctly 401'd,
confirming the proxy adds convenience without weakening ttyd's own
guard. One red herring during that verification: the very first proxied
request 502'd with "no route to host" -- not a NetworkPolicy or RBAC
gap (a throwaway pod in the same namespace reached the same Service
fine at that exact moment), just the Service's endpoint not having
fully converged in the few seconds right after the pod turned
`Running`; retried moments later and it worked, so no fix was needed,
just patience baked into how this was tested.

On the frontend, the instance list moved from `AgentsPage`'s own fetch
up into `App.jsx` (now the single source of truth passed down to both
the sidebar's nav list and the Agents table), since two places
independently polling the same list risked the sidebar and the table
disagreeing right after a create/delete. The terminal view also skips
the dashboard's usual centered-column layout -- an iframe'd terminal
should fill the space it's given, not sit in a narrow reading column.

**Scrolling and copying (issue #83).** Every agent terminal is ttyd →
tmux, and tmux draws on xterm.js's alternate screen, so xterm.js has no
scrollback of its own: whatever scrolls off the top lives only in tmux's
history. With tmux's default `mouse off`, the wheel never reached that
history, so Claude Code (which prints to the normal screen and never asks
for the mouse) couldn't be scrolled at all. opencode could only because
its TUI turns on mouse tracking itself. The entrypoints now start tmux
with `mouse on` and `history-limit 20000` (default 2000), set before
`new-session`. tmux's default wheel binding then decides per pane: if the
app is on the alternate screen or asked for the mouse (the opencode TUI,
and Codex while it shows a full-screen view such as its login screen), the
wheel goes to the app; otherwise it enters copy-mode and scrolls tmux's
history (Claude Code, and anything printed inline). A plain drag is a tmux selection; `set-clipboard on` sends it out as
OSC 52 on release, and the TTY tab routes that to the clipboard
(`web/src/lib/terminalClipboard.js`). Shift/Option+drag forces a raw
xterm.js selection, which is the only way to copy on the instance's own
public ttyd URL, since that page doesn't handle OSC 52. Verified on k8s03:
the wheel scrolls tmux's history for normal-screen output in Claude and
Codex instances and reaches the opencode TUI, and both copy paths reach
the clipboard. Not verified: a logged-in Claude or Codex session (no API
key in the test environment). The behavior is configured by the opencode definition’s `interactive` fields.

### Raw container shell

**Raw container shell access -- a real `sh` inside an instance's
container, from the dashboard, independent of whichever agent is
running.** Deliberately not a second ttyd process baked into the chart
(which would mean another always-on exposed port per instance, guarded
by nothing stronger than the same thin Basic-auth already flagged
elsewhere in this document) -- AgentHive's own backend acts as its
own `kubectl exec` client instead (`Provisioner.Exec`,
`internal/instances/shell.go`, `remotecommand.NewSPDYExecutor` against
the Kubernetes API's `pods/exec` subresource directly), bridged to the
browser over a plain WebSocket (`internal/apiserver/shell.go`,
`gorilla/websocket` -- the first WebSocket library and the first
terminal-emulation frontend library (`@xterm/xterm` + `@xterm/
addon-fit`) either one this project has needed; the existing embedded
ttyd terminal is a plain iframe pointed at a reverse proxy and never
touches either). No chart change at all was needed -- container names
are already fixed and known per branch (`opencode`, `agent` for
Claude/Codex, `task` for any agentType's task-job.yaml), so picking the
right one is a Go-side lookup table, not new chart surface.
`ResolveShellTarget` confirms the target pod/container is actually
Running before ever upgrading the connection, so a finished task
instance's shell attempt 400s with a clear message instead of a raw
Kubernetes API error. The shell starts `cd`'d into `/workspace` when
that path exists, landing the admin somewhere immediately useful
instead of an empty `/`. Verified live: real commands against both
container-name branches, a mid-session browser resize confirmed to
actually resize the remote PTY (`stty size` matching exactly, not just
the initial size), and both error paths (nonexistent instance, finished
task) returning the clean error instead of a raw 500 or a hung socket.

**The shell has two modes: root and agent UID.** The **Bash (root)** tab
runs as the container's own default (root) user, not the non-root user
the agent itself runs as. `kubectl exec`-style access bypasses the
image's `ENTRYPOINT` entirely -- it starts a brand-new process directly
in the container, so none of the generic entrypoint’s own chown-then-`su-exec`-
down dance runs for it. This is standard Kubernetes behavior for any pod
shaped this way, not specific to this feature, but it's a materially
wider blast radius than the agent process itself ever gets, so the
dashboard's shell page says so directly rather than leaving an admin to
assume shell access matches the agent's own restricted permissions.

The **Bash (agent UID)** tab drops to the agent's uid/gid via `su-exec`
(from agent-runtime, always present in the pod). It uses a single
`/bin/sh -c` script that discovers the agent process (the lowest numeric
PID that is a child of PID 1, reading `/proc/<pid>/status`), resolves the
username and HOME from `/etc/passwd`, prints an identity banner, then
`exec su-exec <uid>:<gid> env HOME=... USER=... LOGNAME=... <shell>`.
The shell is non-login `bash` (when the toolbox is mounted) or `sh`
(otherwise), inheriting the pod's environment. If `su-exec` is missing,
the session exits non-zero with an error banner — it never falls back to
root. If the agent process isn't found (e.g., after a crash), it falls
back to uid/gid 1000 (the entrypoint default) with a note in the banner.

## Storage and runtime

### Fleet-wide StorageClass

**Settings panel: fleet-wide StorageClass for every instance's PVCs.**
One admin-set `storageClassName` (`AgentSettingsStore.GetStorageClassName`
/`SetStorageClassName`, same `agent-settings` ConfigMap, a flat key
rather than per-agent-type) applies to every PVC
`charts/agenthive-instance` renders -- config/data/workspace,
code-server-data, buildkitd-cache, registry-data, and persistent PVCs
declared by built-in or custom capabilities -- across all agent
types. One class
for all of them, not configurable per-volume or per-instance, by
design, for now. The Settings panel's dropdown
(`GET /api/settings/storage-class`) lists the cluster's real
StorageClasses (`AgentSettingsStore.ListStorageClasses`, needs a new
cluster-scoped `storage.k8s.io/storageclasses` get/list RBAC rule) so an
admin picks from what's actually there rather than typing a name from
memory; empty means "cluster default," which omits `storageClassName`
from the rendered PVCs entirely rather than setting it to `""` (a real
difference -- an explicit empty string means *no* StorageClass on some
clusters, not "whichever one is marked default"). `StoredSpec.
StorageClassName` snapshots the setting at Create time rather than
re-resolving the fleet setting on each update. Existing agents keep their
original class; a fleet-wide change affects new agents.

### v0.7.0 standalone persistent claims

In v0.7.0, persistent config, data and workspace PVCs are standalone
resources owned by the agent's Helm release, named `<release>-<role>` and
marked `helm.sh/resource-policy: keep`. The AgentInstance's
`spec.volumeClaimNames` records the actual claim names. On the first Update
after upgrading, AgentHive adopts the existing claim-template PVCs and
records their names; the running pod stays up while the Kubernetes
StatefulSet is re-rendered without claim templates. The instance API reports
each observed volume's claim name, requested size, capacity, StorageClass and
resize state.
`readOnlyRootFilesystem` is stored on the AgentInstance spec and passed to
the instance chart.

### Retained volumes

**Per-instance `volumeRetentionPolicy`: `delete` (default) or `retain`
(issue #93).** Deleting an instance deletes its namespace, and with it every
PVC; whether the data survives then depends on each PV's
`persistentVolumeReclaimPolicy`, which for a dynamically provisioned volume
is the StorageClass's (usually `Delete`). `retain` lets an admin keep an
instance's data past its deletion without changing the fleet-wide
StorageClass.

The policy is stored on the instance (`StoredSpec.VolumeRetentionPolicy`,
`spec.volumeRetentionPolicy` on the `AgentInstance` CR, enum-validated by
the CRD). An empty value is normalized to `delete` on Create and Update. It
can be changed at any time: it's only read when the instance is deleted, so
it isn't rendered into the Helm release and changing it never sets
`restartPending`.

**Mechanism.** In the controller's `finalize`, before the Helm uninstall
and the namespace delete, `retainPersistentVolumes` (`provisioner.go`):

1. lists the PVCs in `hive-<id>` and keeps the `Bound` ones whose name maps
   to a retained role (`pvcRole`): `config`, `data`, `workspace` and
   `code-server-data`, whether standalone (`<release>-<role>`) or from the
   StatefulSet's volumeClaimTemplates (`<role>-<workload>-<ordinal>`);
2. for each one's PV, sends a merge patch setting
   `persistentVolumeReclaimPolicy: Retain`, the labels below and the
   `agenthive.io/retained-at` annotation (RFC 3339, UTC). The patch is sent
   even when the PV is already `Retain` (a StorageClass with
   `reclaimPolicy: Retain`), so those PVs are labelled too. It's idempotent,
   so a retried finalize is harmless.

Then the namespace is deleted as usual. The PVCs go with it, and the PVs
stay behind as `Released`, still holding a `claimRef` to the deleted PVC.

| Label | Value |
|---|---|
| `agenthive.io/instance` | Instance name. |
| `agenthive.io/instance-id` | Instance ID (the `<id>` in `hive-<id>`). Unique even if the name is later reused. |
| `agenthive.io/volume-role` | `config`, `data`, `workspace` or `code-server-data`. |
| `agenthive.io/agent-type` | `opencode`, `claude` or `codex`. |

What's not retained:

- `buildkitd-cache` and `registry-data`: a build cache and a scratch
  registry, cheap to rebuild. Always deleted.
- The k8s sandbox namespace's PVCs: they follow the k8s-sandbox
  `autoDeleteNamespace` setting, not this policy.
- An instance whose create never finished (`status.provisioning` still
  set): there's no user data to keep, so the step is skipped.

**Failure is not data loss.** If listing PVCs, reading a PV or patching it
fails (typically: the ClusterRole lacks the `persistentvolumes` rule because
RBAC is managed outside the chart and wasn't updated), finalize returns the
error before anything is deleted. The instance stays `Deleting`, with the
error in `applyError`, and the controller retries with backoff until the
patch succeeds. A PV that's already gone (`NotFound`) is skipped.

**Recovering or removing retained volumes.** AgentHive never touches a
retained PV again; managing it is left to the admin, with `kubectl`:

```sh
# Find an instance's retained PVs (by name, or by ID if the name was reused)
kubectl get pv -l agenthive.io/instance=<name> -L agenthive.io/volume-role
kubectl get pv -l agenthive.io/instance-id=<id>

# Recover: make the PV bindable again, then claim it by name
kubectl patch pv <pv> --type json -p '[{"op":"remove","path":"/spec/claimRef"}]'
# ...and create a PVC in the target namespace with spec.volumeName: <pv>,
# the same storageClassName and accessModes, and a size no larger than the PV.

# Remove for good, including the backing storage
kubectl patch pv <pv> -p '{"spec":{"persistentVolumeReclaimPolicy":"Delete"}}'
kubectl delete pv <pv>
```

Set the policy back to `Delete` before deleting a retained PV: with
`Retain`, `kubectl delete pv` removes only the Kubernetes object and leaves
the backing volume orphaned on the storage system. With `Delete`, the CSI
provisioner removes the backing volume, then the PV. A new instance can't
adopt a retained PV automatically yet; recovery means mounting the PVC in a
pod of your own and copying the data out (or into a new instance's volume).

Verified on k8s03 (democratic-csi): `retain` left all four PVs `Released`
with `Retain` and the labels set; a file written to `/workspace` before the
delete was read back intact from a PVC bound to the retained PV; `delete`
removed all PVs as before.

### Per-instance RuntimeClass

**Per-instance RuntimeClass, for sandboxed container runtimes (gVisor,
Kata Containers).** `StoredSpec.RuntimeClassName`, surfaced as a
dropdown in the create/edit-instance form, populated live from
`AgentSettingsStore.ListRuntimeClasses` (`GET /api/runtime-classes`, a
cluster-scoped `node.k8s.io/v1` RuntimeClass list) rather than requiring
an admin to type a name from memory. Empty (the default) omits
`runtimeClassName` from the pod spec entirely, i.e. whatever the
cluster's own default container runtime is (normally runc). Unlike
StorageClassName, this is a plain pod spec field, not baked into any
StatefulSet volumeClaimTemplate, so it's safe to change on an existing
instance -- Update just rolls the pod. Applies to both the StatefulSet
(persistent mode) and the task Job (`mode: task`).
Verified live against a real cluster with both gVisor and Kata
Containers configured: `kata-qemu` worked end to end (create → Running,
pod's `spec.runtimeClassName` confirmed set). `gvisor` initially did
NOT -- `agent-tools-copy`'s `cp -a /opt/agent-tools-root/. ...` (see
templates/statefulset.yaml) failed with `Operation not permitted`
copying `/dev/null`/`/dev/urandom`/etc., because gVisor's sandboxed
kernel (`runsc`) blocks device-node creation the way a real kernel
(Kata's own VM, or plain runc) doesn't. Root cause: `apk --initdb`
(agents/agent-tools/Dockerfile's alternate-root install) pulls those
device nodes in as part of alpine-baselayout's normal minimal-root
skeleton, but nothing this image's tools actually do ever reads them --
every pod already has its own real `/dev` from the container runtime
regardless of what's copied into it. Fixed by deleting
`/opt/agent-tools-root/dev` at image build time (`agent-tools:v0.1.3`)
instead of special-casing the copy command or shipping a second,
gVisor-specific image -- one image now works under every runtime.
Verified live end to end post-fix: a real opencode instance with
`runtimeClassName: gvisor` reached Running, `git`/`/dev/null` both
confirmed working via `kubectl exec` inside the sandboxed container.

### Rollout strategy for Deployments with an RWO volume

**Every Deployment with a ReadWriteOnce volume must stop its old pod before
starting the new one (issue #50).** The Kubernetes default (`RollingUpdate`,
which for one replica means `maxSurge: 1`, `maxUnavailable: 0`) starts the
new pod first and stops the old one only once the new one is Ready. If the
new pod lands on another node, it can't attach the RWO volume while the old
pod holds it, and the old pod is never stopped: a permanent deadlock on
multi-node clusters.

- **AgentHive's own Deployment** (`charts/agenthive`, saved-configs PVC)
  keeps `type: RollingUpdate` with `maxSurge: 0` / `maxUnavailable: 1`, not
  `Recreate`. Admins upgrade this chart with their own Helm, and Helm 4's
  default server-side apply can't switch an existing Deployment to
  `Recreate`. The API server keeps the defaulted `strategy.rollingUpdate`
  block, which Helm's field manager doesn't own, and rejects the result
  (`spec.strategy.rollingUpdate: Forbidden`). `rollingUpdate: null` in the
  template doesn't help either. Tested on k8s03 with Helm 3.19 and 4.3 in
  every apply mode. Side effect: the new pod is created while the old one is
  still terminating, so a `Multi-Attach error` event for a few seconds is
  expected.
- **Instance-chart Deployments** (`buildkitd`, `registry`) use `Recreate`.
  That chart is only ever applied by AgentHive's embedded Helm v3 SDK, whose
  client-side three-way merge switches the type cleanly. Verified by
  updating an instance created before the change: its registry went from
  `RollingUpdate` to `Recreate` and rolled out normally.
- The strategy in the new manifest already governs the rollout that
  installs it. Upgrading from a chart without the fix to one with it never
  runs two pods at once, so no manual step is needed. Verified on k8s03:
  the same template change ran two pods side by side under the old default
  and never more than one under the new strategy.
- Admins who applied the old workaround (`kubectl patch … Recreate`) and use
  Helm 4 server-side apply need `--force-conflicts` once, because the patch
  owns `.spec.strategy.type`. See `docs/admin/upgrade.md`.

Task handoffs use a file because the child agent needs no new API route,
credential, or network path to submit one. AgentHive gives the run a private
writable handoff path and reads it once when execution ends. Persistent task
handoff data shares that task's output ConfigMap; pruning the task history
removes its handoff with it. Task-mode handoffs use one ConfigMap per run so a
rerun cannot replace an earlier result. The newest 20 run records are kept,
and Kubernetes ownership removes them with the AgentInstance. Finished task
children are still subject to the configured cleanup time, so a parent must
read a handoff before that cleanup.

A task-mode wrapper frames the file after the CLI exits with a generated
nonce, base64 content, and a SHA-256 digest. AgentHive accepts a frame only
when its end marker is last and the digest matches, then removes the frame
from captured output. This lets the CLI run without granting it a route back
to AgentHive and keeps an ordinary transcript from being mistaken for a
submitted handoff. The file is captured once at run completion and is
immutable afterward.
