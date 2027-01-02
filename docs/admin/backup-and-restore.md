# Back up and restore AgentHive

There are two kinds of backup, and you need both to get everything back:

| Backup | What's in it | Who makes it |
|---|---|---|
| **AgentHive backup** (this page) | Settings, users, credentials, definitions, templates and the list of agents with their settings | An admin |
| **[Agent backup](../use/agent-page.md#back-up-an-agent)** | One persistent agent's settings and volumes: its workspace, sessions and files | The agent's owner or an admin |

An AgentHive backup lets you rebuild AgentHive after losing its namespace, or move
its configuration to a new cluster. [What the backup includes](#what-the-backup-includes)
has the full list.

**Keep these yourself, outside the cluster:** your Helm values file, and the
Kubernetes Secrets it refers to. No AgentHive backup contains them.

## Before you start

You need an administrator account, a place outside the cluster to keep the
backup, and a strong passphrase. Keep the passphrase separately from the file:
without it, the encrypted backup cannot be opened. Store both where your
organization keeps recovery material, with access limited to people who need
to restore AgentHive. Test that you can open a backup after making it.

An agent backup can include the code-server volume, which holds the IDE user's home
and may contain git logins, tokens and SSH keys. Protect that file and its
passphrase too.

## What the backup includes

The encrypted file contains AgentHive configuration, records, and optionally
secret values and saved configs. In particular, it can include settings,
users, credentials, definitions, templates, presets, custom skills, image
recipes and agent records. Secret values, local password hashes, personal API
key digests and webhook signing values are included only when selected and
allowed by the UI settings. Saved configs are optional and may contain logins
or session history.

The fleet egress proxy mode is part of the backed-up network settings and is
restored with them. Restoring that mode does not itself replace existing agent
pods; those agents switch at their next pod replacement.

Chat history is an optional backup part. Select **Include chat history** to include questions, notes, answers and linked Telegram accounts. The Telegram bot's token is included only with **Include secret values**; without it, enter the token again after a restore. If a backup containing chat is restored where the chat service is disabled, the restore report says the chat data was skipped.

It omits agents' own access keys, signing keys, internal TLS keys, chat service credentials, task output,
build history, metrics history, and the Helm values file and Secrets it
references. It does not include agent volumes. See the [Storage reference](../reference/storage.md#backup-and-uninstall-boundaries)
for the data held in each part of an installation.

## Make a backup

In AgentHive, open **Settings** and use the **Backup and restore** section to
create a backup. Choose whether to include saved configs and secret values,
then enter a passphrase or use **Generate**. Download the encrypted file and
move it to your protected backup storage. Keep the passphrase in a separate
secure location.

The UI does not offer secret values when authentication is disabled or the
chart setting `backup.ui.secretValues` is `false`. A backup without secret
values still contains credential names and configuration, but not the values
needed to use those credentials. See the [security reference](../reference/security.md#control-plane-backups)
for who can read backup values, and the [administration API guide](../api/guides/administration-api.md#back-up-agenthive)
for the API. To run backups automatically, see
[Back up on a schedule](#scheduled-backup).

## Back up from the command line {#command-line-backup}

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
data. See the [security reference](../reference/security.md#control-plane-backups)
before including Secret values.

## Back up on a schedule {#scheduled-backup}

Set the chart value `backup.serviceAccount.create: true` first. It creates a service
account that can read only what a backup needs, in AgentHive's namespace. Then adapt
this Kubernetes CronJob. It uses an init container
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

## Choose the recovery path

There are two common cases. In both, install AgentHive with its original Helm
values and required Kubernetes Secrets before restoring. Use the same release
name and namespace for a control-plane recovery. Keep a copy of the values file
and the Secrets it references outside the cluster.

### Case A: the control plane is lost, but the cluster is available

Agent namespaces and their volumes may still be running. A restore reconnects
agents whose namespaces are present, without rendering their configuration or
restarting their pods. Their running workloads continue while AgentHive is
reinstalled. A task that was running continues in its pod, but its request and
output history are not in this backup and it is reported as interrupted.

If AgentHive's namespace is stuck in `Terminating`, handle its finalizers in
this order:

1. Stop the old AgentHive pod and make sure its controller cannot restart.
2. In the control-plane namespace, find the `AgentInstance` records whose
   `agenthive.io/teardown` finalizer is blocking deletion. Remove that finalizer
   only after confirming AgentHive is stopped; otherwise its controller may
   tear down the agents or add the finalizer back.
3. Wait for the old AgentHive namespace to finish deleting. If its conditions
   report remaining built-in `AgentCapability` or `AgentDefinition` objects
   with the `agenthive.io/in-use` finalizer, first confirm that no
   `AgentInstance` records remain in the control-plane namespace, then remove
   that finalizer from those remaining built-in objects. A fresh install seeds
   them again. Do not remove finalizers from agent namespaces you intend to
   keep.
4. Install AgentHive again with the same release name and namespace.

Do not remove finalizers from, or delete, the `hive-<id>` namespaces of agents
you intend to keep. Once the control-plane namespace is gone, reinstall with
the same values and follow [Restore the backup](#restore-the-backup).

**Connected agents have a short certificate gap.** A fresh install generates
a new internal certificate authority. Until AgentHive publishes its new
certificate to the still-running agent namespaces and the mounted files
refresh, connected agents' HTTPS calls to AgentHive can fail briefly. The
restore report calls this out. In testing, the new certificate reached
connected agents about 10 seconds after AgentHive started. An agent that fails
in that window only needs to retry; nothing has to be done by hand.

### Case B: the cluster is lost

Install AgentHive on the replacement cluster with the saved values and required
Secrets, adapting storage settings to that cluster. Restore the backup there.
Agents whose namespaces were not recovered appear as **Not deployed**. Their
records and settings return, but their volumes do not. When an owner or admin
uses **Start**, AgentHive creates new volumes and clones repositories again;
for a task agent, Start runs its task again from the beginning. Choose
replacement storage classes during the restore preview when the old classes
are unavailable.

**Fill Not deployed agents from agent backups.** The control-plane backup
doesn't include agent volumes, but an
[agent backup](../use/agent-page.md#restore-from-a-backup) made with
**Back up…** does. Keep those files outside the cluster too, with their
passphrases. To bring an agent's volumes back:

1. After the control-plane restore, open the agent's page as its owner or an
   admin. Its phase is **Not deployed**.
2. Choose **Start**, then **Fill the volumes from a backup file**.
3. Choose the agent's backup file and enter its passphrase. The preview shows
   the volumes and the settings in the file. **Also restore the agent's
   settings** is off by default: the restored record is usually newer than
   the agent backup.
4. Confirm. AgentHive creates the agent, fills its volumes from the file
   before the agent starts, and then starts it.

If the fill fails, the agent stays **Not deployed** with its settings, and
you can try again or start it with empty volumes. For the API, see
[Not deployed agents](../api/guides/working-with-agents.md#not-deployed-agents).

## Restore the backup

Restore only into an empty AgentHive install. The Settings page explains why
restore is unavailable if the install contains agents, credentials, custom
skills, templates or definitions beyond the built-ins. On the empty install,
open **Settings**, then **Backup and restore**, and choose **Restore from a
backup**.

1. Upload the encrypted file and enter its passphrase. AgentHive keeps the file,
   still encrypted, for 24 hours. The preview checks the
   archive without changing anything. Review the backup age and version,
   agent outcomes, storage class replacements, unknown namespaces, and any
   warning that removed users or API keys will return. Choose **Leave out API
   keys** if you don't want personal API keys restored. Confirm only after
   reviewing the plan.
2. AgentHive writes the restored objects, with agents last and parents before
   their children, then restarts. The normal startup migrations run before
   agents reconnect. Sign in again afterward. With local sign-in and secret
   values included, use a password from the backup; without those values, the
   new install's admin account remains.
3. Review and dismiss the restore report. It lists outcomes and reasons, not
   secret values. A successful restore must report no unknown objects.

**An interrupted restore can be finished.** If writing fails, the install
stays blocked and the restore remains marked incomplete across restarts. Fix
the reported cause, return to **Settings** → **Backup and restore**, and use
**Finish the restore** with the same uploaded file. Objects that already match
are skipped. Agents are held during the restore, so this does not delete or
restart their namespaces.

**A backup without secret values needs follow-up.** Restored credentials
without their values show **Needs a value**. Enter the missing value before
using that credential for a new or edited agent. Agents that were already
connected keep their in-namespace copies and continue working; changing or
starting one is blocked if it would replace a working copy with an empty value.
The new install's local admin account is retained when local password hashes
were not backed up.

## AgentInstance records {#agentinstance-backup}

`kubectl get agi -A -o yaml > agi-backup.yaml` saves every agent's record: its
settings, owner and capabilities. Use the file to see how an agent was set up, or
to recreate one by hand.

**This file can't restore an agent.** It has no volumes or other resources, and
applying it to a cluster can be dangerous:

- **The agent's `hive-<id>` namespace still exists:** from v0.8.5, AgentHive
  reconnects to it and updates the agent. Older releases delete the namespace, and
  may delete its data.
- **The namespace is gone:** you get a fresh agent, without the old data.
- **Deleting a live record to replace it deletes its agent.** Removing the
  record's finalizer first doesn't prevent that while AgentHive runs, because the
  controller adds it back.

## Metrics history

No AgentHive backup includes [agent metrics](install.md#optional-agent-metrics). They have their own
volume, which is deleted for good when you set `metrics.enabled` to `false`. Back up
that volume separately if you need the history.

## Alternatives and limits

Velero and etcd snapshots can help recover a whole cluster, including
Kubernetes resources and persistent volumes when configured for them. They
need cluster-level access and are broader than an AgentHive control-plane
backup. They do not by themselves provide AgentHive's restore checks, protect
running agents from records restored without status, or solve differences in
storage classes and cluster configuration. Use them as part of a cluster
disaster-recovery plan, and test that plan separately.

This control-plane backup restores configuration and records, not agent data.
For a lost cluster, restored agents have new empty volumes and must clone
repositories and rerun tasks as described above. For additional API options,
see the [administration API guide](../api/guides/administration-api.md#restore-agenthive).
