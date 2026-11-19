# Design note: CRDs and a reconcile loop for instance state

Status: **implemented** (tracking issue #135): the CRD (#138), the CR store
and migration (#139), the controller (#140), the asynchronous API (#147) and
status with steps and conditions (#141), released in v0.4.0, and the
removal of the migrated ConfigMaps and the migration code after it (#142).
Where the
implementation differs from this proposal: a cluster-side failure keeps the
wanted spec rather than being reverted; CRs are named by instance ID with a
name-claim ConfigMap; `?wait=true` keeps synchronous API calls available.

This note looks at two founding decisions in
[`docs/architecture.md`](../architecture.md):

- ["The cluster is the database"](../architecture.md#the-cluster-is-the-database):
  no external DB; state lives in ConfigMaps and Secrets.
- "No reconcile loop, no CRD" (now replaced by [The AgentInstance controller](../architecture.md#the-agentinstance-controller)):
  every operation is a synchronous sequence of Kubernetes calls plus one
  Helm action, run inside the HTTP request.

**Conclusion:** keep the first, with typed records. Replace the second.
Move instance state to a CRD reconciled by a controller in the same
binary. Keep Helm and `charts/agenthive-instance` as the rendering engine.
Do this before the multi-user (#111) and templates (#105) epics.

## Contents

- [Where state lives today](#where-state-lives-today)
- [Decision 1: no external database](#decision-1-no-external-database)
- [Decision 2: synchronous provisioning vs. a reconcile loop](#decision-2-synchronous-provisioning-vs-a-reconcile-loop)
- [Proposed design](#proposed-design)
- [Migration](#migration)
- [Costs and risks](#costs-and-risks)
- [Phasing](#phasing)
- [Open questions](#open-questions)
- [Alternatives considered](#alternatives-considered)

## Where state lives today

| State | Storage | Code |
|---|---|---|
| Instance desired state | One ConfigMap per instance, `instance-<name>`, JSON `StoredSpec` under `spec.json` | `internal/instances/store.go` |
| Fleet-wide settings (images, harness, LLM endpoints, routing, sandbox quota, skills, repositories, ...) | One ConfigMap, `agent-settings`, flat keys and JSON blobs | `internal/instances/agent_settings.go`, `repos.go`, `routing.go`, `toolbox.go` |
| Credentials | ConfigMap (metadata) + Secret (values) per credential | `internal/credentials/manager.go` |
| Custom skills | ConfigMap per skill | `internal/instances/customskills.go` |
| Saved configs | Tarballs on an RWO PVC mounted into AgentHive | `internal/instances/savedconfigs.go` |
| Rendered workload state | Helm release Secrets in each `hive-<id>` namespace | `internal/helmutil` |

Mutations run inside HTTP handlers (`Provisioner.Create`/`Update`/`Delete`,
with a 15-minute `mutatingHandlerTimeout`). Failures are undone by
`defer`-based rollback. Two ad hoc background loops already exist:
`TaskWatcher` (polls task Jobs) and `RunConfigEditorReaper`.

## Decision 1: no external database

**Keep it.** What works:

- Nothing extra to run, back up or migrate. An etcd backup covers
  AgentHive's state, and `kubectl get configmap -n agenthive` is a full
  inventory with the UI down.
- Atomic name reservation (`Store.Reserve`, a create-only ConfigMap
  write) gives uniqueness without transactions (#110).
- Concurrent settings saves already retry on conflict
  (`updateConfigMapData`).
- Large blobs are already kept out of etcd: saved configs go on a PVC and
  task output is capped.
- At this scale (dozens to low hundreds of instances), a labelled `List`
  is cheap.

An external DB (Postgres, SQLite on a PVC) wouldn't fix any open issue.
It would add a second source of truth to keep consistent with the cluster,
which is where the real state (namespaces, pods, PVCs) lives anyway.

What doesn't work is the **shape** of the records: untyped JSON inside
ConfigMaps.

- **No audit or history (#1).** A ConfigMap can't tell "an admin set
  this" from "stale test data".
- **No referential integrity (#101).** References from instances to
  credentials, skills and repositories are guarded by hand-written in-use
  checks (`referencingInstances`, `DeleteCustomSkill`). Nothing covers
  deletes done outside AgentHive.
- **No schema and no versioning.** `StoredSpec` grows field by field with
  no validation at the storage layer. The #110 identity change needed
  `ErrLegacyInstance` handling and a manual migration runbook
  (`agentic-migrate-v0.3.md`).
- **One settings object.** Every fleet-wide setting shares one ConfigMap:
  one 1 MiB cap, one `resourceVersion` to contend on.
- **More entities are coming:** templates (#105), users and ownership
  (#111), network-policy presets (#100). Each would be another ConfigMap
  layout plus more hand-written integrity code.

CRDs fix all of this and still keep the cluster as the database. They
give schema validation (OpenAPI), versioning, a `status` subresource,
ownerRefs and finalizers, per-type RBAC, and the API server's audit log.

## Decision 2: synchronous provisioning vs. a reconcile loop

The original reasoning (architecture.md): a reconcile loop is more
machinery than "an admin-driven tool provisioning a handful-to-dozens of
instances" needs, and the trigger to revisit is drift. Drift hasn't been
the problem. The problem is the synchronous model itself: there is no
durable intent, and nothing resumes interrupted work or collects what it
left behind.

| Issue | Root cause under the synchronous model |
|---|---|
| #108: AgentHive shutdown mid-create orphans an instance | All the work lives in one request. `Shutdown` waits 10s, the pod has a 30s grace period, Helm hooks can take 5m (`hookTimeout`). The rollback `defer`s never run. |
| #126: a rejected update leaves the k8s sandbox (admin RoleBinding) behind | `ensureK8sSandbox` runs before `validateCapabilities`. With no reconciler, a side effect not recorded in the spec is never collected. |
| Roadmap: Create isn't resumable | Same cause. Recovery is "Delete, then retry clean". Rollback relies on `defer`, which `:=` shadowing already broke once (AGENTS.md). |
| #42: detailed status and deployment progress | It asks for named steps, conditions, `202 Accepted` and polling. That's a controller's `status`, built by hand. |
| #40: toggling code-server fails on immutable `volumeClaimTemplates` | A Helm upgrade can only patch. Deciding to recreate an object belongs to a controller. |
| #48, #56, #37: changes not reaching pods, stuck pods | Fixed by reactive logic attached to `Update` (`stuckpod.go`) instead of a loop comparing desired and observed state. |
| `TaskWatcher`, `RunConfigEditorReaper` | Polling loops already exist, one per feature. |

The roadmap also no longer matches "admin-driven":

- **#111 multi-user:** non-admin users create and own agents. Per-user
  authorization over CRs is plain Kubernetes RBAC or a single owner check.
- **#105 agents creating agents:** with CRDs, an agent can get a Role
  that lets it `create` an `AgentInstance` (or an
  `AgentInstance` with only `spec.template` set) in one namespace, without
  reaching AgentHive's admin API.
- GitOps (Argo CD/Flux) becomes possible for free.

### Why keep Helm

The chart, `buildValues` and the capability registry are the bulk of the
domain logic. They work, and they're verified live. A reconciler can call
the same `helmutil.Installer.InstallOrUpgrade` with the same values, so the
migration changes *who calls it and when*, not *what gets rendered*.

The catch: Helm's release Secrets are a second state store, and a failed
upgrade leaves the release `failed` (#40). That's acceptable at first. A
later step could render with Helm's engine and apply with server-side
apply (see [Open questions](#open-questions)).

## Proposed design

```
           REST API / UI                kubectl / GitOps / agents (RBAC)
                 │                                   │
                 ▼                                   ▼
        ┌───────────────────── kube-apiserver ─────────────────────┐
        │  AgentInstance CRs (agenthive.io/v1alpha1)               │
        │  spec = desired state      status = phase/conditions     │
        └──────────────────────────────┬───────────────────────────┘
                                       │ watch
                 ┌─────────────────────▼──────────────────────┐
                 │ agenthive binary                            │
                 │  - REST API: validates, writes CRs, 202     │
                 │  - controller (controller-runtime, leader-  │
                 │    elected): reconcile → namespace, quota,  │
                 │    NetworkPolicy, sandbox, Secrets, Helm    │
                 └─────────────────────┬──────────────────────┘
                                       ▼
                     hive-<id> namespace + Helm release
```

### `AgentInstance` CRD

- Namespaced, in AgentHive's own namespace, like the Store ConfigMaps
  today, so a user's or agent's RBAC can target it.
- `spec`: today's `StoredSpec` desired-state fields. Moving them over is
  mechanical; most already have JSON tags and Go types in
  `internal/instances/types.go`.
- No secret material in `spec`. The existing rule stands: credentials are
  referenced by name, and the controller copies values into the instance
  namespace.
- `status`:
  - `phase` (today's `Phase` values),
  - `conditions` (`NamespaceReady`, `SandboxReady`, `SecretsSynced`,
    `ReleaseDeployed`, `WorkloadReady`, `RestartPending`, ...),
  - `observedGeneration`,
  - `steps` for #42's progress view,
  - `id`/`namespace` once allocated,
  - task-mode results (`taskStatus`, `taskCompletedAt`). Large task
    output stays out of the CR (see Open questions).
- Printer columns for `kubectl get agentinstances`: name, agent type,
  phase, age.

### Controller

- controller-runtime manager in the same binary, with leader election, so
  `replicas: 1` still works and a second replica becomes possible later
  (see saved configs below).
- `Reconcile` is idempotent and ordered. Each step converges on its own:
  1. validate
  2. allocate ID and namespace
  3. namespace, quota and NetworkPolicies
  4. sandbox
  5. Secrets from credentials
  6. restore saved config, clone
  7. Helm `InstallOrUpgrade`
  8. stuck-pod replacement
  9. status

  Each step reuses today's `Provisioner` code, which loses its `defer`
  rollbacks: an interrupted reconcile just resumes. This covers #108 and
  the non-resumable-create roadmap item.
- A **finalizer** (`agenthive.io/teardown`) runs `teardownInstance`
  (release, namespace, sandbox) before the CR goes away, so an orphan only
  happens if someone strips the finalizer by hand.
- The sandbox namespace and other side effects are driven by `spec` and
  recorded in `status`. A sandbox that `spec` doesn't ask for gets removed
  (#126's class of leak).
- Watches: owned Jobs and StatefulSets in `hive-*` namespaces (by label,
  through a cache filtered on `app.kubernetes.io/managed-by=agenthive`).
  This replaces `TaskWatcher`'s poll.
- Immutable-field changes (#40): when a StatefulSet's
  `volumeClaimTemplates` must change, the controller deletes the
  StatefulSet with `--cascade=orphan` (keeping pods and PVCs) and lets
  the Helm upgrade recreate it. Or it rejects the change with a clear
  condition; that's a policy choice.

### REST API

- Routes stay as they are. Handlers validate the request, including
  everything `CheckCreateAvailable` does today, so the dialog still gets
  fast synchronous errors (the AGENTS.md dialog rule).
- Handlers write the CR and return `202 Accepted` with the CR's current
  view. The UI polls (it already polls the list) and shows
  `status.steps` and `status.conditions`.
- Optionally, a validating admission webhook or CEL
  `x-kubernetes-validations` gives kubectl- and GitOps-created CRs the same
  validation. CEL first, since it needs no webhook to run.

### Other state

- **Settings:** stay on the `agent-settings` ConfigMap at first. Later,
  move to one or a few typed cluster-wide or singleton CRs
  (`HiveSettings`), which gives validation and audit-log coverage for #1.
- **Credentials:** stay as Secrets. Instance → credential references can
  be checked by the controller and shown as a `CredentialsResolved`
  condition, which helps #101.
- **Custom skills and templates (#105):** candidates for CRDs of their
  own (`AgentSkill`, `AgentTemplate`), once the pattern exists.
- **Saved configs:** stay on the RWO PVC. That PVC is the only thing
  pinning AgentHive to one replica. Move it to object storage or an OCI
  artifact in the bundled registry only if HA becomes a requirement.

## Migration

- `charts/agenthive` installs the CRDs (in `crds/`, or templated with
  `helm.sh/resource-policy: keep` so `helm uninstall` doesn't delete every
  instance record). The ClusterRole gains the `agenthive.io` resources and
  `watch` on what the controller watches.
- On startup, a one-time migration converts every `instance-<name>`
  ConfigMap into an `AgentInstance`, `status` included. The `ID` and
  `namespace` are preserved, so nothing in `hive-<id>` changes and no pod
  restarts. The ConfigMap is kept, labelled `migrated`, for one release,
  and then removed. (Implemented: v0.4.0 migrates; later releases delete
  the migrated ConfigMaps and refuse to start if a record was never
  migrated, #142.)
- The first reconcile of a migrated CR must be a no-op Helm upgrade.
  Verify that on k8s03 against instances created by the previous release.
- Pre-v0.3.0 legacy records (`ErrLegacyInstance`) are not migrated. They
  stay as they are today. (After #142 a leftover one stops startup like any
  unmigrated record; `ErrLegacyInstance` is gone.)
- This is breaking for API clients (asynchronous mutations) and for
  installs (CRDs). It ships as `feat!` with Upgrade notes, plus an update
  to `agentic-upgrade.md`.

## Costs and risks

- **CRD lifecycle:** Helm doesn't upgrade CRDs in `crds/`. That needs a
  documented step, or templated CRDs. Each schema change is an API version
  question; start at `v1alpha1` and add conversion webhooks only when
  needed.
- **Asynchronous UX everywhere.** Update is blocking today on purpose (an
  admin waits to see whether the save took). The UI has to wait on
  `observedGeneration` and conditions instead. #42 wants that anyway.
- **More moving parts:** watches, caches, leader election and requeue
  behaviour. controller-runtime is a large dependency, though client-go
  and the Helm SDK are already in.
- **Two state stores (CR + Helm release)** until/unless Helm's apply
  path is replaced.
- **Testing:** reconcile logic needs envtest or fake-client tests, plus
  live verification of interruption (kill the pod mid-reconcile) on k8s03.

## Phasing

0. **Independent of this note:** fix #126 by validating the merged spec
   before any side effect in `Update`.
1. `AgentInstance` CRD, the controller with Create/Update/Delete through
   the existing `Provisioner` steps, the finalizer, the ConfigMap → CR
   migration, and the API returning `202`.
2. TaskWatcher and stuck-pod replacement move into the reconciler. `status.steps`
   and `status.conditions` are exposed in the UI (#42). #108 is closed by
   construction.
3. Multi-user (#111) and templates (#105), designed on CRDs.
4. Optional: `HiveSettings` CR(s) (#1), skills/templates CRDs, saved configs
   off the RWO PVC, Helm render + server-side apply.

## Open questions

- **CR name:** the instance name (keeps today's atomic uniqueness for
  free) or the ID (needed if #111 makes names unique per user rather than
  globally; uniqueness then needs a separate mechanism). Settled: the ID
  (implemented), and #111 makes names unique per owner with a per-owner
  name claim ([`multi-user.md`](multi-user.md), section 3.1).
- **Task output:** keep it in the CR (capped, as today), or move it to a
  ConfigMap or the saved-configs PVC so CR reads stay small.
- **Helm SDK vs. render + server-side apply:** the second drops release
  Secrets and `failed` releases, but loses `helm list`/`helm history` as a
  debugging tool and Helm hooks (the clone and restore Jobs use them).
- **Validation path for kubectl- and GitOps-created CRs:** CEL rules only,
  or a webhook for cross-object checks (credentials exist, toolbox rules).
- **Should the REST API stay the only write path for humans,** with RBAC
  on CRs reserved for automation and agents?

## Alternatives considered

- **Keep the synchronous model and patch its gaps:** drain on shutdown
  (#108), validate first (#126), startup orphan reconciliation, a
  hand-built progress tracker (#42). Each is reasonable alone. Together
  they amount to a reconcile loop without the framework, and #111/#105
  would add more.
- **External database (Postgres/SQLite):** fixes typing and audit, but adds
  a stateful dependency and a second source of truth, and does nothing
  for interrupted operations.
- **A full Helm-operator (Operator SDK's Helm-based operator) instead of
  Go:** loses the Go-side logic (capabilities, credential copying,
  validation, stuck-pod handling) that doesn't fit in a chart.
