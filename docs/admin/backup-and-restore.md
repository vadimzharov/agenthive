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
agent data. Agent volume backup and restore is covered separately by [agent
backups](../use/credentials.md).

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
for who can read backup values, and the [administration API guide](../api/guides/administration-api.md#control-plane-backups)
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

If AgentHive's namespace is stuck in `Terminating`, wait until the old
AgentHive process has stopped before handling its teardown finalizer. First
inspect the namespace's remaining resources and confirm the old control plane
cannot restart; then remove the `agenthive.io/teardown` finalizer from affected
AgentInstance records so the namespace can finish deleting. Do not delete the
`hive-<id>` namespaces for agents you intend to keep. Reinstall AgentHive with
the same values, then follow [Restore the backup](#restore-the-backup).

**Connected agents have a short certificate gap.** A fresh install generates
a new internal certificate authority. Until AgentHive publishes its new
certificate to the still-running agent namespaces and the mounted files
refresh, connected agents' HTTPS calls to AgentHive can fail briefly. The
restore report calls this out. The expected delay needs confirmation during
the live verification round.

### Case B: the cluster is lost

Install AgentHive on the replacement cluster with the saved values and required
Secrets, adapting storage settings to that cluster. Restore the backup there.
Agents whose namespaces were not recovered appear as **Not deployed**. Their
records and settings return, but their volumes do not. When an owner or admin
uses **Start**, AgentHive creates new volumes and clones repositories again;
for a task agent, Start runs its task again from the beginning. Choose
replacement storage classes during the restore preview when the old classes
are unavailable.
