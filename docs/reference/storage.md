# Storage {#storage}

AgentHive stores durable state in Kubernetes resources and PVC-backed files; it has no external database. This page inventories the main storage locations, lifecycle boundaries and what the encrypted control-plane backup includes. Object names and optional resources below are based on the current code and charts. The control-plane namespace is the Helm release namespace (often `agenthive`); instance namespaces use a generated 12-character ID, not the user-visible instance name.

## Quick reference

| Data | Kind and name | Namespace | Content and sensitivity |
|---|---|---|---|
| Instance records | `AgentInstance` `<id>` | Control plane | Desired spec and observed status, including task summaries and status details. Capability settings are stored in `spec.capabilities`. Treat as potentially sensitive; passwords are kept separately. |
| Capability definitions | `AgentCapability` `<capability-id>` | Control plane | Capability definitions seeded at startup and customized by administrators. |
| Fleet settings | ConfigMap `agent-settings` | Control plane | Fleet-wide settings and integration configuration. Treat as potentially sensitive. |
| Credentials | ConfigMap and Secret `credential-<id>` | Control plane | The ConfigMap contains credential metadata; the Secret contains credential values. |
| Custom skills | ConfigMap `agenthive-skill-<name>` | Control plane | `skill.json` (skill description and body). |
| Task requests and outputs | ConfigMaps `agenthive-task-req-<id>-<task-id>` and `agenthive-task-output-<id>-<task-id>`; task-mode output `agenthive-task-output-<id>` | Control plane | Requests, prompts, results and task output; treat as potentially sensitive. |
| Internal TLS | Kubernetes Secret `agenthive-internal-tls` | Control plane | Serving certificate, private keys and CA certificate for the in-cluster HTTPS listener. |
| Capability migration marker | Kubernetes ConfigMap `agenthive-capability-migration` | Control plane | Records completion of the capability-map migration (`capabilities-map: v1`) and the build version. |
| Transient password handoff | Secret `agenthive-pending-<id>` | Control plane | Short-lived password update handoff; deleted after application or stale cleanup. |
| Saved agent configs | PVC `agenthive-saved-configs` with `<id>.tar.gz` and `<id>.json` files (legacy files may use the name) | Control plane | Agent configuration snapshots can include logins, session history and credentials. |
| Agent metrics (optional) | PVC `agenthive-metrics` with `<instance-id>/YYYY-MM-DD.jsonl` files | Control plane | Per-container CPU and memory samples, retained for seven days. Turning metrics off removes this PVC and its history; deleting an agent removes its directory. |
| API keys | Secret `agenthive-key-<id>` | Control plane | A digest and metadata, not the raw API key. Still restrict access to the Secret. |
| BuildKit TLS | Secrets `<release>-buildkit-tls` and `<release>-buildkit-client-tls` | Build and instance namespaces, when BuildKit is enabled | TLS certificates and private keys. |
| Helm release history | Secret `sh.helm.release.v1.<release>.v<N>` | Control plane and instance release namespaces | Chart manifests and values; may contain password values. |
| Instance workload state | PVCs, chart resources and Go-managed Kubernetes objects | `hive-<id>` and optional capability/build namespaces | Agent configuration, data, workspace, attached credentials and workload configuration; exact resources depend on instance settings and enabled capabilities. |
| Ephemeral process state | In-memory caches and sessions | AgentHive process | Lost on process restart; see [In-memory state](#in-memory-state). |

Tasks run on a persistent agent keep their files on the agent's workspace volume,
under `/workspace/.agenthive/tasks/<task-id>/`: the prompt (`instructions`), the
readable output (`out.log`), the handoff (`handoff.md`), the session ID
(`session.id`) and the exit code. AgentHive keeps the folders of the newest 20
tasks, the same number of task records it keeps. When a new task starts, older
folders are removed, except a folder without an exit code that is younger than
the new task's timeout (a task that may still be running). The raw CLI event
stream is not saved. Agents created before v0.9.3 may still have `events.jsonl`
files in their task folders; they go when their folder is removed.

## Control-plane namespace

The namespace is the Helm release namespace. AgentHive writes the following objects there. Object names below use the release namespace; chart and Go code receive that namespace as configuration, so `agenthive` is a common default rather than a required namespace:

- **Instance records:** `AgentInstance` custom resources (`agentinstances.agenthive.io`), named by the generated instance ID. `spec` is desired state; `status` is observed state. The older `instance-<name>` ConfigMaps are migration remnants, not current records. The `agentinstances.agenthive.io` and `agentcapabilities.agenthive.io` CRDs are kept by Helm on uninstall.
- **Name claims:** `agenthive-name-<owner-key>-<instance-name>` ConfigMaps reserve names. Credential-name claims use `agenthive-credname-<owner-key>-<name>`; short-lived lock claims use `agenthive-credname-lock-<owner-key>-<name>`. These are coordination metadata, not the records themselves.
- **Fleet settings:** `agent-settings` stores settings keys used for storage, routing, harness/capability configuration, repositories and other fleet options. The `agent.definitionSettings` key stores per-definition resource overrides separately from AgentDefinition resources; the chart seeds it once, then live settings remain authoritative. It is mutable configuration, not a safe-to-publish inventory; do not dump its contents when inspecting storage.
- **Credentials:** each library item uses a ConfigMap and Secret both named `credential-<id>`. The ConfigMap's `meta.json` is metadata; the Secret holds values for SSH, environment-variable or registry credentials. Labels include `agenthive.io/credential-kind` and `agenthive.io/credential-id`.
- **File credentials:** the library's `credential-<id>` Kubernetes Secret stores the file content. When attached, AgentHive copies it into the `<release>-files` Kubernetes Secret in the agent namespace; the chart mounts that Kubernetes Secret read-only at `/etc/agenthive/files` in the agent containers.
- **Custom skills:** `agenthive-skill-<name>` ConfigMaps, labelled `agenthive.io/custom-skill=true`, store a `skill.json` payload. Built-in AgentCapability definitions are seeded into the `AgentCapability` CRD; administrator edits to those definitions are stored in the same resources.
- **Tasks:** persistent task requests and captured output use separate ConfigMaps. Requests are labelled with task state, task ID and instance ID; output records are labelled with task ID and instance ID. One-shot task-mode output uses `agenthive-task-output-<id>` and label `agenthive.io/task-output=true`. Prompts, output and logs can contain private or secret material; do not read them as part of a metadata inventory.
- **Transient password handoff:** `agenthive-pending-<id>` Secrets temporarily carry password changes to the controller and are deleted after application; stale pending objects are cleaned up.
- **System and auth Secrets:** `agenthive-proxy-token-key`, `agenthive-session-key`, `agenthive-local-users` (when local auth is enabled), and the one-time `agenthive-initial-admin` (when created). Treat their contents as secret. API-key Secrets are named `agenthive-key-<id>`; only a digest is stored, but Kubernetes access should still be restricted.
- **Internal TLS:** the `agenthive-internal-tls` Kubernetes Secret stores the listener's serving certificate and private key, the CA certificate and CA private key.
- **Saved configs:** the `agenthive-saved-configs` PVC backs files mounted into the AgentHive Deployment. Current files are `<id>.tar.gz` plus `<id>.json`; older name-based files can remain. Archives may contain logins, session history and credentials.
- **Agent metrics:** when `metrics.enabled` is true, the separate `agenthive-metrics` PVC stores daily JSON-lines files by stable instance ID. It defaults to 10Gi (the documented minimum), keeps seven days, and is removed with the history if the feature is turned off. Agent deletion removes its history during cleanup; renaming keeps it.
- **Migration marker:** the `agenthive-capability-migration` Kubernetes ConfigMap records `capabilities-map: v1` and the build version after the leader completes the capability migration.
- **Helm state:** the control-plane release is stored in Helm release Secrets in this namespace. Release data includes chart values and manifests and should be treated as sensitive. The controller also uses a Lease named `agenthive-controller` for leader election.

The AgentHive chart also creates its Deployment, Service, service account, RBAC and optional ingress/HTTPRoute or proxy NetworkPolicy. These are chart resources, not additional application state stores. The two CRDs (`agentinstances.agenthive.io` and `agentcapabilities.agenthive.io`) have `helm.sh/resource-policy: keep`; other chart resources generally follow Helm uninstall behavior unless noted. Some Go-created resources are outside the control-plane release and can remain after uninstall.

## Instance namespaces

Each instance uses namespace and Helm release `hive-<12-character-id>`. The display name is not used for Kubernetes object names. Capabilities may create namespaces such as `hive-<id>-sandbox`, `hive-<id>-registry`, `hive-<id>-build`, or `hive-<id>-<capability-short-name>`; which namespaces exist depends on the instance's enabled capabilities and capability definitions.

### Workload objects and credentials

When internal TLS is enabled, AgentHive publishes the `agenthive-ca` Kubernetes ConfigMap in `hive-<id>`; it contains the public CA certificate mounted into agent workloads.

In `hive-<id>`, AgentHive applies a quota (`opencode-instance-quota`), limit range (`opencode-instance-limits`), ingress policies (`default-deny-ingress` and `allow-exposed-ports`), and the `agent-sa` ServiceAccount. AgentHive-owned objects use the `app.kubernetes.io/managed-by=agenthive` label where the creator applies it. Instance release-history Secrets use the `sh.helm.release.v1.<release>.v<N>` pattern; the release name equals the namespace. In restricted mode, a Cilium policy named `allow-gateway-ingress` is conditional on the Cilium CRD and gateway setting. Helm-rendered workload objects include the agent StatefulSet or task Job, Services, auth Secrets, and ConfigMaps such as `<release>-agent-entrypoint`, optional `<release>-agent-files`, and enabled `<release>-skill-<name>` objects. Ingresses or HTTPRoutes depend on routing settings; browser, code-server and terminal objects depend on enabled capabilities and agent type. The agent workload name is selected from the instance's agent type/name, so workload-derived names vary.

The chart-rendered auth Secrets include `<workload-name>-server-auth`; `browser-auth` is rendered only when the browser is enabled. These passwords are chart values and can therefore be present in Helm release history. AgentHive separately creates `<release>-ssh`, `<release>-env` and `<release>-docker-config` Secrets through the Kubernetes API. Credential values in these Secrets are not supplied to Helm as values. Capability extensions may create additional managed Secrets, ConfigMaps, services, routes and PVCs according to their definitions. Generated extension Secrets use `<namespace>-<capability-id>-ext` in the instance namespace when the extension declares secrets.

BuildKit, when enabled, uses namespace `hive-<id>-build`; its cache PVC and workload are named `<release>-buildkitd-cache` and `<release>-buildkitd`, and its NetworkPolicy is `<release>-buildkitd-network-policy`. BuildKit also uses `<release>-buildkit-tls` in that namespace and `<release>-buildkit-client-tls` in the instance namespace; when registry credentials are attached, `<release>-docker-config` is copied into the build namespace. The Go-managed build namespace also gets `buildkit-quota` and `buildkit-limits`. The registry capability uses `hive-<id>-registry` when enabled. Capability namespaces get a `default-deny-ingress` policy, `agent-<short-name>-quota` and `agent-<short-name>-limits`; access policies depend on the capability definition. When its role requests the allowed sandbox ClusterRole, the capability namespace gets the `agent-sa-sandbox` RoleBinding. These are conditional resources, not a promise that every installation has each object.

### BuildKit cache

The BuildKit cache PVC is 20Gi. BuildKit garbage collection is enabled by
default, with limits derived from that size: it keeps 10% of the volume
reserved, tries to keep 20% free, and caps the cache at 70% of the volume.
Garbage collection runs between builds, so a single large build can still go
past the cap while it runs. These limits are fixed defaults in this release
and cannot be configured. The cache is disposable: garbage collection and loss
of the PVC can make later builds slower, but do not remove agent workspace data.
For an agent with bundled BuildKit, choose **Reset build cache** from the
agent page's **More actions** menu to empty it. Running builds fail while the
BuildKit daemon is stopped; the agent pod is not restarted. Deleting the cache
claim with a `Retain` reclaim policy leaves its persistent volume (PV) in
`Released` state for an administrator to recover or clean up. The action is
not available when the agent uses an external `BUILDKIT_HOST`.

The agent Kubernetes StatefulSet, the clone Kubernetes Job, and the task
Kubernetes Job all use `fsGroupChangePolicy: OnRootMismatch`. Kubernetes
re-applies group ownership to volume files only when the volume's root
directory doesn't match, rather than on every restart. This makes restarts of
agents with large volumes faster.

### Working directory

Agents start in `/workspace`, the workspace volume's mount point, or in the
cloned repository's subdirectory when the agent has exactly one repository.
Since v0.7.1 this applies to persistent opencode agents too; before, they
started in `/`.

### Persistent volumes and deletion

The agent namespace's `requests.storage` quota is at least 100Gi and grows
when its PVCs need more space: AgentHive sets it to the greater of 100Gi or
the total requested size of the agent's PVCs plus 20Gi. For task agents, this
counts the workspace PVC only when the workspace is persistent; a temporary
(emptyDir) workspace doesn't charge storage quota. When restoring a saved
config, its config PVC is counted. Persistent agents count their config, data,
and workspace PVCs. AgentHive recomputes the quota when it creates or updates
the agent.

### Temporary home folder {#home-folder}

Each agent pod has a temporary home folder with a size limit. The built-in
default is **10Gi**; administrators can change it under **Settings → Storage →
Default volume sizes**, and an agent can have its own size. The limit uses node
disk only as the folder grows; it does not reserve that space in advance.

Files stored in the home folder count toward the limit. Mounted config, data
and workspace volumes do not: they keep their data across a pod restart. If
the home limit is exceeded, Kubernetes replaces the pod. Everything else in
home, `/tmp` and running background processes are lost. Existing agents
without their own size use a changed fleet default after **Update** and
**Restart**.

### Temporary workspace for tasks {#temporary-workspace-for-tasks}

Task agents can use a **temporary workspace** instead of a persistent volume.
It stores the workspace in a temporary directory on the node (a Kubernetes
`emptyDir` with a `sizeLimit`), rather than provisioning a PVC. This is
faster to start, uses no storage quota, and is deleted when the task ends.

**Size.** The workspace size is set by the **Temporary workspace size** field
under **Advanced** in the create dialog. When left empty, a temporary workspace uses the fleet's
**Temporary workspace** default (set in **Settings → Storage → Default volume
sizes**), not the 40Gi persistent workspace default. The per-agent
`storageWorkspaceSize` field sets the size regardless of workspace type.

**Limits and eviction.** The temporary workspace has a hard size limit. For a
task with a temporary workspace, the container's ephemeral storage limit is
the workspace size plus the home folder size. Its storage request remains the
workspace size; the home limit does not reserve extra node disk. Other
ephemeral use, such as `/tmp`, the toolbox copy and the writable container
layer, also counts toward the container limit. Exceeding a limit can evict the
pod and fail the task.

**What you lose.** With a temporary workspace:
- The **Workspace** tab after the task finishes shows a note that the workspace
  was deleted.
- **Volume retention** can't be used (the API rejects the combination).
- A **re-run** clones fresh rather than reusing the previous workspace.
- The workspace uses the node's own disk: the pod requests its full size
  when it's scheduled, so a node without enough free disk can't run it.

**Webhook-triggered tasks** use a temporary workspace by default. A webhook
target's template can override this by choosing **Keep workspace** (persistent).

PVC names depend on the workload mode and options:

- Since v0.7.0, persistent agents use standalone `<release>-config`, `<release>-data` and `<release>-workspace` PVCs. These are owned by the instance Helm release and have `helm.sh/resource-policy: keep`, so Helm uninstall does not remove them directly; instance deletion removes the namespace and its claims.
- Agents migrated from earlier releases keep the claim names they already used (for example, `<role>-<statefulset-name>-0`). AgentHive records the adopted names in the AgentInstance `volumeClaimNames` map, and the next render uses those names. A v0.7.0 Update migrates the claims while leaving the running pod in place; see [Agent lifecycle](../concepts/agent-lifecycle.md#4-upgrading-agenthive).
- Restoring a saved config and `cloneRepo.enabled` can also use standalone claims before v0.7.0; task agents use standalone `<release>-workspace` because Kubernetes Jobs have no claim templates.
- Enabled BuildKit has `<release>-buildkitd-cache` in the build namespace. The registry chart uses `registry-data` in its own namespace when that capability is enabled. Capability-provided PVC names and namespaces come from their definitions; code-server storage is one such optional capability PVC.

**Growing and retaining volumes:** persistent config, data and workspace
claims can grow when their StorageClass allows expansion; they cannot
shrink. The optional code-server IDE claim follows the same rules. The instance
response reports observed claim names, requested sizes, capacity, StorageClass
and resize status. If an operator expands a claim by
hand, AgentHive never shrinks it back: the next time the agent is saved in
**Edit** (or its volumes are migrated), the stored size is raised to the
claim's live size. Until then, the instance response shows the live capacity
next to the stored size.

The instance Data volume is shared by agent caches, state, terminal uploads
and, for Claude Code, Codex and pi, the installed agent CLI: `agent-cli/<package>@<version>`
(about 400 MB per version). Only the current version is kept.
Uploads live under `$AGENTHIVE_UPLOADS_DIR` and the directory is created when a
file is first uploaded, so a full Data volume does not prevent the agent from
starting. Builds can grow Go's cache substantially. Check usage with
`df -h ~/.cache` and `du -sh ~/.cache/go-build` (for opencode, inspect its
configured Go cache under `~/.local/share/opencode/go/build-cache`). To reclaim
Go build cache, run `go clean -cache`; this removes reusable build artifacts
and later builds may take longer. Remove unneeded uploads with the path shown
by `$AGENTHIVE_UPLOADS_DIR`. When Data is full, uploads return 507; free space
in the agent terminal and retry.

### Folders to keep in home {#agent-home-folders}

The writable home directory is temporary. AgentHive mounts each agent's
configured config, data, uploads and skills paths from persistent volumes;
other files under home are deleted when the pod is recreated. Persistent agents
can opt into keeping additional home folders with `keepHomeFolders`. The list
starts empty. The UI offers `.config` and `.local` as ready-made choices, and
the API also accepts up to four other folders under home. A selected folder is
stored as `home-keep/<folder>` on the existing Data volume, so it uses that
volume's capacity and is not affected by the temporary home size setting.

The Data volume is mounted at `~/.cache` for most agent types. AgentHive places
an empty cover mount over its internal `home-keep` directory there, so clearing
`~/.cache` does not remove kept folders. Removing a folder from the list
unmounts it but leaves its data on the Data volume; selecting it again restores
access. Adding a folder to an existing agent starts that folder empty. Copy
anything that must be kept to `/workspace` before adding it.

Kept folders can contain logins and other sensitive data. They are included in
agent backups because those backups include the Data volume. Saved configs
archive only the agent's configured config directory and do not include kept
home folders. See [Agent backups](security.md#agent-backups) for the access
boundary.

The v0.7.0 standalone config, data and workspace claims carry
`helm.sh/resource-policy: keep`, so a Helm uninstall leaves those PVC
objects behind. On normal AgentHive-managed instance deletion, the instance
namespace is deleted: **Delete** leaves the PV reclaim policy to the
StorageClass/PV, while **Retain** first changes the bound volume's reclaim
policy to `Retain` so its data can outlive the namespace. The annotation
protects a PVC from that Helm release's uninstall, not namespace deletion.
A capability namespace with `deletePolicy: retain` is left behind on
instance deletion; AgentHive removes its managed `agent-sa-sandbox`
RoleBinding and `default-deny-ingress` / `allow-same-namespace` policies,
but other resources remain in that namespace. A retained namespace is
excluded from AgentHive's namespace-deletion wait, so its resources are not
cleaned up by the instance teardown.

On **AgentHive-managed instance deletion**, `volumeRetentionPolicy: retain` patches the reclaim policy of bound PVCs matching the `config`, `data`, `workspace` and `code-server-data` name roles to `Retain` before the instance release and namespace are deleted. This matcher can include both StatefulSet claim names and standalone claim names; it does not retain BuildKit cache or registry-data PVs. With the default `delete` policy, PV reclaim is left to the StorageClass/PV. A PVC annotation and the PV's reclaim policy are different mechanisms: whether a backing volume survives PVC deletion depends on the PV reclaim policy and storage provisioner. Retained PVs are left `Released` and need operator-managed recovery and cleanup.

### Rollback volumes

When a rollback replaces an agent's volumes, it creates new PVCs named
`<release>-<role>-r1` (or `-r2`, `-r3`, etc. for subsequent rollbacks).
The namespace's storage quota must have room for both the old and new
volumes simultaneously. After the agent runs on the new volumes, the old
set is deleted. If the rollback fails after the switch, the volumes are
switched back and both sets are kept (so the next rollback creates `-r2`).
If it fails before the switch, the new volumes are deleted and the agent
is untouched.

## Secret material and APIs

Secret values can exist in Kubernetes Secrets, saved-config archives, agent PVCs, task output/logs and configuration supplied to agents. Some rendered passwords also occur in instance Helm release data. AgentHive's API includes password read-back and routes for task output, logs, shells and saved-config editing; configuration and other responses can also contain sensitive information. Do not infer that an API response is safe solely from its route or read-only scope. See the [API reference](../api/index.md) and [Security reference](security.md) for endpoint behavior and access controls. Do not read stored Secret data, task output, logs, full settings or Helm values for routine inventory.

## In-memory state

Some state is intentionally process-local, including browser authentication caches, local-auth user/rate-limit state, proxy JWKS and Kubernetes discovery caches, config-editor sessions and background reaper state. It is lost on restart and is not a substitute for the persistent objects described above. Local-auth user data itself is backed by its Kubernetes Secret; only the loaded in-memory view and rate limits are process-local.

## Backup and uninstall boundaries

The encrypted [control-plane backup](../admin/backup-and-restore.md) covers selected AgentHive state. The [backup and restore guide](../admin/backup-and-restore.md) describes its recovery procedure. It does not include agent volumes or cluster deployment inputs. The backup registry reports unknown AgentHive ConfigMaps and Secrets so they can be reviewed.

| Data | Control-plane backup |
|---|---|
| Agent records | Included, with selected status needed to reconnect agents safely. |
| Fleet settings, capability and definition resources, templates, presets, custom skills and image recipes | Included, preserving built-in edit markers where applicable. |
| Credentials and local users | Metadata is included. Secret values and local password hashes are included only when secret values are selected and allowed. Without them, credentials need values entered again and the new local admin account is retained. |
| Personal API keys | Included only with secret values; the backup holds their digests, not raw API keys. Agents' own access keys are not included. |
| Saved configs | Optional; may contain logins and session history. |
| Agent volumes | Use an [agent backup](security.md#agent-backups) to save one agent's settings and volumes in an encrypted file. The user with its passphrase restores it through AgentHive. |
| Capability and build workload volumes | Not included. Back these up separately if their data must survive cluster loss. |
| Helm values and Secrets referenced by those values | Not included. Store them in the deployment's secure backup system. |
| Signing keys, internal TLS keys, task output, build history and metrics history | Not included. Signing and TLS material is generated again; history is not restored. |

Saved configs, agent backups, and **Retain volumes on delete** preserve different data. A [saved config](../use/credentials.md#saved-configs) is a snapshot of one agent's config volume, kept on the `agenthive-saved-configs` PVC in the control-plane namespace; its owner (or an admin) starts a new agent from it. Agent backups contain one agent's settings and volumes in an encrypted file; its user restores it through AgentHive, and administrators can read the volumes in the backup. Retain volumes on delete keeps that agent's volumes in its namespace after deletion; an administrator can recover them from the cluster, but they are not a portable backup. These mechanisms have different access and recovery boundaries. An etcd snapshot or cluster backup system can capture broader resources; see [Back up and restore](../admin/backup-and-restore.md#alternatives-and-limits) for its recovery procedure.

`helm uninstall <release> -n <control-plane-namespace>` removes chart-managed control-plane resources except AgentHive's CRDs, which are annotated `helm.sh/resource-policy: keep`. It does not delete the namespace itself or run AgentHive's instance teardown. AgentInstance records and dynamically created objects can therefore remain, while their instance namespaces/releases and workloads continue to exist without the controller managing them. The chart-managed `agenthive-saved-configs` PVC has no keep annotation and is removed with the release; the backing PV outcome is governed separately by its reclaim policy. Uninstall is not an instance-deletion or cleanup procedure. See [Uninstall AgentHive](../admin/uninstall.md) before uninstalling.

## Metadata-only inventory

Only inspect resources belonging to an instance you own and are authorized to inspect. The examples below require the ID of your own disposable/test instance; they intentionally select names, kinds or status only and never print `.data`, Secret values, task output, settings, or Helm values. Do not use broad all-namespace listings for credentials, API keys, tasks or other users' objects.

```sh
kubectl get agentinstance <your-test-id> -n <control-plane-namespace> \
  -o custom-columns=NAME:.metadata.name,PHASE:.status.phase
kubectl get cm,secret,pvc,networkpolicy,resourcequota,limitrange,serviceaccount,service,statefulset,job,deployment \
  -n hive-<your-test-id> -o name
kubectl get cm,secret,pvc,networkpolicy,resourcequota,limitrange,serviceaccount,service,deployment \
  -n hive-<your-test-id>-build -o name
kubectl get ns -l agenthive.io/instance-id=<your-test-id> -o name
```

If BuildKit is enabled for your test instance, use the second command with `hive-<your-test-id>-build`. For a capability namespace, use that command with `hive-<your-test-id>-sandbox` or the applicable `hive-<your-test-id>-<short-name>`. `kubectl get all` is not a complete inventory: it omits ConfigMaps, Secrets, PVCs, NetworkPolicies, quotas, limits, service accounts, CRDs/custom resources and several route kinds. A name-only resource list also does not establish whether optional resources should exist; compare it with the instance's enabled capabilities and settings.


### code-server volumes

The code-server capability uses a standalone PVC for the IDE user's home and its settings, extensions and other saved files. Capability persistent volumes, including this IDE volume, use the StorageClass saved for the agent when it was created; an empty setting leaves the class unset so Kubernetes selects its default. With agent configuration inheritance off, it mounts at `/home/coder`. With inheritance enabled, it mounts at `$HOME/.local/share/code-server` inside the agent's shared home volume, which is code-server's default user-data path. Its **IDE volume size** setting accepts Kubernetes quantities of at least 1 Gi. Left empty, a new agent gets 5 Gi and an existing volume keeps its current size. Setting a larger size in **Edit → Capabilities → code-server IDE → Configure** grows the volume. Like the other persistent volumes, it cannot shrink; AgentHive rejects a shrink or a growth request when the volume's storage class does not allow expansion. If an operator expanded the claim manually, the renderer retains the larger live request. The agent's existing home, config and data PVCs remain separate chart volumes; none is a StatefulSet `volumeClaimTemplate`.
