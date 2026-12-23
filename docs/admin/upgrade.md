# Upgrade, back up and uninstall

Upgrading AgentHive restarts only the AgentHive pod: running agents keep
running. For how a new release then reaches existing agents, and when to
use Update or Restart, see [Agent lifecycle](../concepts/agent-lifecycle.md).

**Prefer a guided upgrade?** Point your AI coding agent at
[`agentic-upgrade.md`](https://github.com/vadimzharov/agenthive/blob/main/agentic-upgrade.md).
It finds your install, reads the release notes of every version you skip,
proposes the values-file changes, and upgrades and verifies after you
confirm.

**Upgrading from below v0.3.0 to v0.3.0 or newer** needs a second step:
agents created before v0.3.0 keep running but are no longer managed (they
disappear from the UI and API) until they're moved to their new
`hive-<id>` namespaces. Hand
[`agentic-migrate-v0.3.md`](https://github.com/vadimzharov/agenthive/blob/main/agentic-migrate-v0.3.md)
to your agent right after the upgrade; it migrates them one at a time,
keeping logins, session history, files and hostnames.

## Upgrade

**Agent resource defaults.** A one-time migration moves built-in definitions
that differ from their shipped version only in resource values into **Settings
→ Agent resources**, then restores the shipped definition. Definitions with
other edits stay unchanged; copy their resource values to that Settings page,
then select **Reset to built-in** on the **Harness → Agents** tab. Existing
agents keep their saved per-agent resource values as overrides. Clearing a
field in the edit dialog makes that agent follow the fleet default. Fleet CPU
limits can affect an older agent until it is re-rendered; resource changes
then appear as **Update available**.

Edited core capability skills are kept on upgrade. The catalog flags
**Newer built-in available** when the bundled skill has changed; review the
difference and re-edit your version or revert to the built-in skill.

### 1. Read the release notes

Read the [GitHub Release](https://github.com/vadimzharov/agenthive/releases)
of **every** version between the one you run and the one you're upgrading to,
not only the latest. Check your current version with
`curl <agenthive-url>/api/version` or `helm list -n agenthive`.

Each release starts with the sections that matter for an upgrade:

- **⚠️ Upgrade notes**: breaking changes, and the steps each change needs
  (renamed or removed chart values, API changes, manual migrations). If a
  release has no such section, it needs nothing special.
- **Chart values changes** (app releases): a diff of
  `charts/agenthive/values.yaml` since the previous release. If you set a key
  that was renamed or removed, update your values file before upgrading.

Below those is the full list of changes. agent-tools releases
(`agent-tools-vX.Y.Z`) and agent-runtime releases (`agent-runtime-vX.Y.Z`)
are published separately. See
[step 3](#3-after-the-upgrade) for when they affect you.

### 2. Upgrade

**Before upgrading, make and check an encrypted control-plane backup.** Follow
[Back up and restore](backup-and-restore.md) to keep the archive and passphrase
separately and confirm the archive can be read. This protects AgentHive
configuration if the control plane is lost; it does not include agent volumes.

Changing `auth.mode` changes user identities and can leave existing agents
and other resources with their previous owners. Plan the change using
[Switching auth.mode](sign-in.md#switching-authmode) before upgrading.

**Before upgrading to v0.7.1:** if your values set
`auth.networkPolicy.enabled: true` with `auth.mode: local` or `none`, remove
the setting or set it to `false`. The chart now accepts this setting only
with `auth.mode: proxy` and otherwise stops the upgrade with an error.

Upgrade in place, with the same release name and namespace, and pass your
values file explicitly:

```sh
helm upgrade agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  --version <x.y.z> -n agenthive -f agenthive-values.yaml
```

> **Upgrading from v0.5.1 or earlier** requires `auth.mode` to be set. If your
> values file doesn't include it, add `auth.mode: none` or pass
> `--set auth.mode=none` on the command line. Without it, the chart will
> fail to render.

> **Upgrading to v0.7.0:** if your installation has agents, upgrade to
> v0.6.8 or later first and let its capability migration finish before
> upgrading to v0.7.0. Back up the AgentInstances before that migration:
> `kubectl get agi -A -o yaml > agi-backup.yaml`. Keep it as a record of
> each agent's settings: releases before v0.8.5 can delete running agents
> when records are re-created from it (see [AgentInstance records](#agentinstance-backup)). v0.6.8 writes the
> `agenthive-capability-migration` completion marker after its migration.
> Without the marker, the v0.7.0 chart refuses to render the CRD change, and
> the AgentHive pod refuses to start. Fresh installs and installs with no
> AgentInstances are exempt; v0.7.0 writes the marker at startup.
>
> After the control plane upgrade, every existing persistent agent shows
> **Update available** with **Volumes need migrating**. Use **Update** or
> **Update all** to adopt its existing PVCs as standalone claims. The
> volumes and data are kept and the pod keeps running during migration; the
> agent then shows **Restart pending**. Task agents are unaffected. Once an
> agent's volumes have migrated, rolling AgentHive back below v0.7.0 is
> unsupported: roll forward. Releases before v0.8.5 can delete agents when
> records are re-created from the pre-upgrade AgentInstance backup (see [AgentInstance records](#agentinstance-backup)).

- Prefer `-f <your values file>` over `--reuse-values`. `--reuse-values`
  keeps every value from the previous install, including old image
  overrides, and ignores new chart defaults.
- If you lost your values file, `helm get values agenthive -n agenthive`
  prints the values you set.
- Only the AgentHive pod restarts. Running agents aren't touched.
- Never uninstall and reinstall to upgrade: that deletes the saved-configs
  PVC.

> **Multi-node clusters.** Chart versions after 0.1.0 stop the old AgentHive
> pod before they start the new one, because its saved-configs volume can
> only be attached to one node at a time
> ([#50](https://github.com/vadimzharov/agenthive/issues/50)). This already
> applies to the upgrade that installs such a version, so no workaround is
> needed. A `Multi-Attach error` event for a few seconds while the old pod
> shuts down is normal.
>
> Only chart **0.1.0** can hang on a multi-node cluster (the new pod waits
> for the volume, the old pod never stops). If you're installing or
> upgrading to 0.1.0 itself, switch the Kubernetes Deployment to `Recreate` first, or
> while it's stuck:
>
> ```sh
> kubectl -n agenthive patch deploy agenthive --type merge \
>   -p '{"spec":{"strategy":{"type":"Recreate","rollingUpdate":null}}}'
> ```

> **Did you apply that `kubectl patch` earlier, and do you use Helm 4?** Helm 4
> installs with server-side apply by default (`helm get metadata agenthive -n
> agenthive` shows `APPLY_METHOD: server-side apply`). Then the next upgrade
> fails with `conflict with "kubectl-patch" … .spec.strategy.type`, because
> the patch now owns that field. Run that one upgrade with `--force-conflicts`;
> later upgrades don't need it. Helm 3 (no `APPLY_METHOD` line) and Helm 4
> client-side apply aren't affected.

Check the result:

```sh
kubectl -n agenthive rollout status deploy/agenthive
curl -fsS <agenthive-url>/api/version    # the new version
```

### Network policy setting

Since v0.7.2 the network policy is a live setting on the Settings page.
The first start of v0.7.2 or later stores it from `networkPolicy.mode` and
`networkPolicy.ingressFrom`; from then on the stored setting wins. Change it
on the Settings page, not in chart values.

v0.7.7 removed `networkPolicy.exposedPorts` and
`networkPolicy.ciliumGatewayIngress`. Their old defaults (`open` and `auto`)
are accepted and ignored, so `--reuse-values` upgrades keep working. Any other
value makes Helm fail the upgrade and keep the current release unchanged:
check your values with `helm get values agenthive -n <ns>` and delete those
keys before upgrading. An install that has run v0.7.2 or later already has its
mode stored and needs no replacement value. When upgrading from before v0.7.2, set
`networkPolicy.mode` to `open`, `restricted` or `restricted-cilium`; the
removed values are no longer translated.

### Internal TLS certificate source

The built-in certificate remains the default. To enable cert-manager, install
its CRDs first, then set `tls.internal.certManager.issuerRef` to an existing
`Issuer` or `ClusterIssuer`. Set `caFrom` only when the issued Kubernetes Secret does not
contain its CA bundle at `ca.crt`; point it to a Kubernetes ConfigMap or Kubernetes Secret and key
in the AgentHive namespace. See [Install AgentHive](install.md#in-cluster-https)
for the values shape and [Security reference](../reference/security.md#optional-cert-manager-source)
for the trust model.

AgentHive publishes the old and new CA certificates to managed agent
namespaces before serving the new certificate. It waits five minutes after
the bundle has reached every managed namespace, then switches certificates;
it retains both CA certificates for 24 hours before retiring the old one.
The controller saves transition state so it can resume after a restart.

To switch back when using `helm upgrade --reuse-values`, explicitly clear
both optional values so the chart removes the cert-manager `Certificate`:

```sh
helm upgrade agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  --version <x.y.z> -n agenthive --reuse-values \
  --set tls.internal.certManager.issuerRef=null \
  --set tls.internal.certManager.caFrom=null
```

AgentHive keeps the cert-manager Kubernetes Secret after switching back; an administrator
may remove it after the transition is complete. Check **Settings → Cluster status →
Internal TLS** to follow readiness and transition status.

### Built-in templates

The first upgrade that includes built-in templates adds four templates
(**Developer**, **Orchestrator**, **K8s triage**, **AgentHive helper**).
Each upgrade updates built-in
templates that you haven't edited. An edited template stays as it is and
shows **New default** on the Templates page. A hidden template remains
hidden after an upgrade. If your users shouldn't see a built-in template,
hide it on the **Templates** page.

The AgentHive role gets access to `agenttemplates/status`. If you manage
the chart's RBAC yourself, add it, or the templates aren't created.

### AGENTHIVE_API_KEY removed in v0.9.6

Agent pods no longer receive `AGENTHIVE_API_KEY`. Prompts and scripts in an
agent pod that used the variable should use `ah` or read the instance key
from `/etc/agenthive/access/api-key`. Local use of `AGENTHIVE_API_KEY` is
unchanged.

Existing agents keep the variable until they are re-rendered: choose
**Update** (or edit and save the agent), then **Restart**. A Restart alone
doesn't re-render the agent (see
[Upgrading AgentHive](../concepts/agent-lifecycle.md#4-upgrading-agenthive)).

### 3. After the upgrade

- **Agent-tools image.** The chart's `instanceDefaults.toolsImage` only seeds
  the **Harness** catalog while that catalog is still empty, so upgrading
  the chart doesn't change the tools image of an existing install. If the release
  notes recommend a newer agent-tools release, add it on the Harness page
  (Toolbox tab) and make it the default.
- **Toolbox catalog entries (v0.8.3).** A new install gets **Developer**,
  **Minimal**, and **Kubernetes**, with **Developer** as the default. On an
  existing install, **Minimal** and **Kubernetes** are added once; the
  current default is kept, and a shipped entry deleted by an administrator
  is not added again. The two added images are pulled from GHCR. If the
  cluster uses a registry mirror, mirror both images too, or delete their
  entries on the Harness page.
- **Code-server volume class (v0.9.4).** Before v0.9.4 the code-server IDE
  volume (`<agent namespace>-code-server-data`) ignored the storage class
  set on the **Settings** page and was created on the cluster's default
  class. v0.9.4 gives it the agent's class, but Kubernetes can't change the
  class of an existing claim, so an affected agent fails its next Update
  with `spec is immutable` until the claim is re-created. Run
  [`hack/migrate-1170-code-server-pvc-class.sh`](https://github.com/vadimzharov/agenthive/blob/main/hack/migrate-1170-code-server-pvc-class.sh)
  once: without arguments it lists the affected agents, and with `--apply`
  it re-creates their claims. Running agents are stopped and started again,
  stopped agents stay stopped. **The IDE data on those volumes (settings,
  extensions, files in the IDE's home) is lost.** It needs `kubectl`, `curl`
  and `jq`, `AGENTHIVE_URL`, and an administrator's `AGENTHIVE_API_KEY`
  unless sign-in is off. Installs with no storage class on the **Settings**
  page, or whose default class is that class, have nothing to change.
- **Agent-runtime image.** Unlike the toolbox, `instanceDefaults.runtimeImage`
  is read on every start, so a newer chart default takes effect by itself.
  A runtime image saved on the Harness page (Toolbox tab → **Agent
  runtime**) overrides it, field by field: clear the tag there to follow
  the chart again. If you mirror images to your own registry, mirror the
  new agent-runtime tag too, and set `instanceDefaults.runtimeImage`.
- **Instance records are `AgentInstance` resources.** v0.4.0 moved each
  instance's record from its `instance-<name>` Kubernetes ConfigMap into an
  `AgentInstance` on its first start (same ID and namespace; no pod
  restarts), logging `store: migrated instance ...` per instance, and kept
  the ConfigMaps as its rollback path. **Releases after v0.4.0 can't do
  that migration**: from an older version, upgrade to v0.4.0 first, check
  that `kubectl -n agenthive get agentinstances` lists every instance, then
  upgrade further. Later releases delete the migrated ConfigMaps on their
  first start (`store: deleted old instance record ...`). If they find a
  record that was never migrated, they don't start (the pod crash-loops),
  change nothing, and name the records in the log.
- **Existing agents** keep running the configuration they were created
  with. Changes that apply on an agent's next update (routing, capability
  images, sandbox quotas) reach it when you run its Update, or edit and
  save it; it shows **Restart pending** if the change needs a pod restart.

### Rolling back

```sh
helm history agenthive -n agenthive
helm rollback agenthive <revision> -n agenthive
```

Rolling back to v0.4.0 or later works. Rolling back to a release from
before the `AgentInstance` migration (v0.3.x or older) isn't possible once
a release after v0.4.0 has started: it deletes the old `instance-<name>`
ConfigMaps those versions read, so they would see no instances at all.

**v0.7.0 migrations.** Rolling back below v0.7.0 after the CRD change or
volume migration is unsupported: roll forward. Don't re-create
`AgentInstance` records from the pre-upgrade backup to get there; see
[AgentInstance records](#agentinstance-backup).

**Rolling back to v0.8.2 or older.** Before rolling back, open **Harness →
Toolbox**, clear **Tools provided** on every toolbox entry, and save. Older
versions cannot read catalogs that contain command lists, so leaving any
list populated prevents agents from being created after rollback.

**Rolling back to v0.8.3 or older.** Switch **Agent egress** back to
**Open** on the Network page first and wait for the agents' policies to
be removed. Older versions don't manage egress policies, so a Restricted
fleet would stay restricted with nothing to change it.

### Egress presets

The first upgrade that includes egress presets adds the **EgressPreset**
CRD and seeds two built-in presets (**Internet only**, **Unrestricted**),
both Optional. The **Network** page gains the **Agent egress** switch
(Open by default) and the **Egress presets** section. Existing agents are
unaffected: the switch starts on **Open**, so no egress policies are
applied until an admin switches to **Restricted**.

The AgentHive role gets access to `agenthive.io/egresspresets`. If you
manage the chart's RBAC yourself, add it, or the presets are not created.

## Back up

### Encrypted control-plane backup

The `agenthive backup` command writes an encrypted archive of AgentHive's
configuration. Keep a passphrase of at least 16 characters in a file that
only the backup process can read; AgentHive never stores the passphrase.
Pass the file path with `--passphrase-file`, and store the completed archive
separately from the passphrase:

```sh
agenthive backup --passphrase-file /run/secrets/backup-passphrase \
  --output /work/agenthive-backup.age
agenthive backup inspect --passphrase-file /run/secrets/backup-passphrase \
  /work/agenthive-backup.age
```

Kubernetes Secret values are left out unless `--include-secret-values` is
set. The `inspect` command reads the complete archive and prints its manifest
and per-kind counts; it never prints object contents or Kubernetes Secret
data. For the UI workflow, recovery steps and limits, see [Back up and restore](backup-and-restore.md). See the [security reference](../reference/security.md#control-plane-backups)
before including Secret values.

For a schedule, the chart can create the dedicated, namespace-scoped reader
with `backup.serviceAccount.create: true`. This CronJob uses an init container
to make the archive, then a separate container to upload the encrypted file.
The passphrase and a projected Kubernetes service account token are mounted
only in the init container. The copy container sees only the encrypted file.
Replace the example images and destination with versions and storage that you
operate.

```yaml
apiVersion: batch/v1
kind: CronJob
metadata:
  name: agenthive-backup
  namespace: agenthive
spec:
  schedule: "17 2 * * *"
  concurrencyPolicy: Forbid
  jobTemplate:
    spec:
      template:
        spec:
          serviceAccountName: agenthive-backup
          automountServiceAccountToken: false
          restartPolicy: OnFailure
          securityContext:
            runAsNonRoot: true
            runAsUser: 1000
            fsGroup: 1000
          affinity:
            podAffinity:
              requiredDuringSchedulingIgnoredDuringExecution:
                - topologyKey: kubernetes.io/hostname
                  labelSelector:
                    matchLabels:
                      app: agenthive
          initContainers:
            - name: backup
              image: ghcr.io/vadimzharov/agenthive:<version>
              command: ["/app/agenthive"]
              args:
                - backup
                - --passphrase-file
                - /run/backup-passphrase/passphrase
                - --namespace
                - agenthive
                - --include-secret-values
                - --include-saved-configs
                - --saved-configs-dir
                - /var/lib/agenthive/saved-configs
                - --output
                - /work/agenthive-backup.age
              volumeMounts:
                - name: archive
                  mountPath: /work
                - name: passphrase
                  mountPath: /run/backup-passphrase
                  readOnly: true
                - name: kube-api
                  mountPath: /var/run/secrets/kubernetes.io/serviceaccount
                  readOnly: true
                - name: saved-configs
                  mountPath: /var/lib/agenthive/saved-configs
                  readOnly: true
          containers:
            - name: copy
              image: curlimages/curl:<version>
              command: ["sh", "-ec"]
              args:
                - >-
                  curl --fail --show-error --upload-file
                  /work/agenthive-backup.age
                  "$BACKUP_DESTINATION/agenthive-$(date -u +%Y%m%dT%H%M%SZ).age"
              env:
                - name: BACKUP_DESTINATION
                  value: https://backup.example.com/agenthive
              volumeMounts:
                - name: archive
                  mountPath: /work
                  readOnly: true
          volumes:
            - name: archive
              emptyDir: {}
            - name: passphrase
              secret:
                secretName: agenthive-backup-passphrase
                defaultMode: 0440
                items:
                  - key: passphrase
                    path: passphrase
            - name: kube-api
              projected:
                sources:
                  - serviceAccountToken:
                      path: token
                      expirationSeconds: 3600
                  - configMap:
                      name: kube-root-ca.crt
                      items:
                        - key: ca.crt
                          path: ca.crt
                  - downwardAPI:
                      items:
                        - path: namespace
                          fieldRef:
                            fieldPath: metadata.namespace
            - name: saved-configs
              persistentVolumeClaim:
                claimName: agenthive-saved-configs
```

The saved-configs volume is ReadWriteOnce, so the required pod affinity places
the Job on the node running AgentHive. The Kubernetes scheduler also honors
the volume's own node constraints. Configure the copy container's destination
credentials through its own identity; do not mount the passphrase or the
Kubernetes API token into it. Remove `--include-secret-values` if the backup
does not need those values.

### AgentInstance records {#agentinstance-backup}

`kubectl get agi -A -o yaml > agi-backup.yaml` saves every agent's record:
its settings, owner and capabilities. Use the file to see what an agent was
configured with, or to recreate one by hand through the UI or the API.
This file is an inventory, not a complete restore: it doesn't include
agent volumes or the other resources needed to restore an installation
([#985](https://github.com/vadimzharov/agenthive/issues/985)). From v0.8.5,
if a record is re-created while its original namespace still exists, the
controller adopts that namespace and updates the agent. Earlier releases
delete the namespace in this situation. If the namespace is already gone,
the record creates a fresh agent; this does not restore the old data.

!!! warning "A record backup does not restore an agent"
    From v0.8.5, re-creating a record while its original `hive-<id>`
    namespace still exists makes the controller adopt that namespace and
    update the agent. Releases before v0.8.5 instead delete the namespace
    and may delete its data. If the namespace is already gone, the record
    creates a fresh agent. Deleting a live record to replace it still
    deletes its agent; while AgentHive runs, removing the record's finalizer
    first doesn't stop that because the controller adds it back.

### Agent metrics history

Agent metrics are opt-in. When enabled, the chart creates a dedicated PVC. Setting `metrics.enabled` to `false` removes that PVC and permanently deletes its collected history; enabling it again starts with an empty volume. Back up the metrics volume separately if its history must survive turning the feature off.

See the [Back up and restore guide](backup-and-restore.md) for AgentHive's
encrypted control-plane backup and recovery procedure. Agent volumes, the Helm
values file and the Secrets it refers to need separate backup planning. The
[Storage reference](../reference/storage.md) lists what is stored and what the
control-plane backup includes.

## Uninstall {#uninstalling}

Delete the agent instances from the UI first, and wait until they're gone
from the list. Each one lives in its own namespace and Helm release, and
uninstalling AgentHive doesn't remove them. Then:

```sh
helm uninstall agenthive -n agenthive
```

The `agenthive-saved-configs` PVC is removed with the release; the backing
PV outcome depends on its reclaim policy. AgentHive's CRDs
(`agentinstances`, `agentcapabilities`, `agentdefinitions`,
`agenttemplates` and `egresspresets`, all `.agenthive.io`) are
**kept** (`helm.sh/resource-policy: keep`). Uninstall does not run instance
teardown: records, instance namespaces, releases, workloads and dynamically
managed objects can remain, without the controller managing them. Review the
[Storage reference](../reference/storage.md) for the inventory and lifecycle limits before
uninstalling. Remove the CRDs only after handling any remaining records:

```sh
kubectl get agentinstances -A        # should be empty
kubectl delete crd agentinstances.agenthive.io
```

An `AgentInstance` left behind keeps its `agenthive.io/teardown` finalizer,
which only AgentHive removes, so deleting the CRD (or the namespace) would
hang on it. Either reinstall AgentHive and delete the instance properly, or
drop the finalizer -- this deletes the record only, not the instance's
`hive-<id>` namespace, which you then delete yourself:

```sh
kubectl -n agenthive patch agentinstance <id> --type merge -p '{"metadata":{"finalizers":null}}'
```

The capability definitions (`AgentCapability` objects in AgentHive's
namespace) have a finalizer too, `agenthive.io/in-use`, which AgentHive
removes only while it runs and no agent uses the capability. After
`helm uninstall` nothing removes it, so deleting AgentHive's namespace or
the `agentcapabilities.agenthive.io` CRD hangs. Once the agents are gone,
clear it first:

```sh
kubectl -n agenthive get agentcapabilities -o name | \
  xargs -r -I{} kubectl -n agenthive patch {} --type merge -p '{"metadata":{"finalizers":null}}'
kubectl delete namespace agenthive
kubectl delete crd agentcapabilities.agenthive.io
```

