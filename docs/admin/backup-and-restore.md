# Back up and restore AgentHive

A control-plane backup saves AgentHive's settings, users, credentials, definitions,
templates and agent records in one encrypted file. Use it to rebuild AgentHive
after losing its control-plane namespace, or to move its configuration to a new
cluster. It does not back up agent volumes.

## Before you start

You need an administrator account, a place outside the cluster to keep the
backup, and a strong passphrase. Keep the passphrase separately from the file:
without it, the encrypted backup cannot be opened. Store both where your
organization keeps recovery material, with access limited to people who need
to restore AgentHive. Test that you can open a backup after making it.

The backup is for an AgentHive control plane, not a copy of everything in the
cluster. It does not contain the Helm values file or Kubernetes Secrets that
file refers to, such as OIDC client credentials, proxy credentials or image
pull credentials. Keep those in your deployment's secure configuration store.
It also does not contain agent volumes; those include workspaces and other
agent data. Back up agent volumes separately with the storage backup process
for your installation. An agent backup can include the code-server volume,
which now contains the IDE user's home and may hold git logins, tokens and SSH
keys saved in the IDE; protect that file and its passphrase.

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
for automated backups and API details.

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
you can try again or start it with empty volumes. API clients use
`POST /api/instances/{id}/restore`; see
[Not deployed agents](../api/guides/working-with-agents.md#not-deployed-agents).

## Restore the backup

Restore only into an empty AgentHive install. The Settings page explains why
restore is unavailable if the install contains agents, credentials, custom
skills, templates or definitions beyond the built-ins. On the empty install,
open **Settings**, then **Backup and restore**, and choose **Restore from a
backup**.

1. Upload the encrypted file and enter its passphrase. The preview checks the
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

## What the backup includes

The encrypted file contains AgentHive configuration, records, and optionally
secret values and saved configs. In particular, it can include settings,
users, credentials, definitions, templates, presets, custom skills, image
recipes and agent records. Secret values, local password hashes, personal API
key digests and webhook signing values are included only when selected and
allowed by the UI settings. Saved configs are optional and may contain logins
or session history.

It omits agents' own access keys, signing keys, internal TLS keys, task output,
build history, metrics history, and the Helm values file and Secrets it
references. It does not include agent volumes. See the [Storage reference](../reference/storage.md#backup-and-uninstall-boundaries)
for the data held in each part of an installation.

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
