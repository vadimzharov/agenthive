# Design note: backing up and restoring AgentHive's configuration

Status: **agreed** with the maintainer on 2026-12-13 (tracking issue #985,
v0.9.0). Decisions marked *(maintainer)* were made explicitly; the others
were proposed in this note. No code exists yet; the work is split into the
phases under [Phasing](#phasing).

**Conclusion:** an admin downloads one **encrypted file** that holds
AgentHive's configuration: settings, users, credentials, definitions,
templates and agent records. The same file can be made by a command, so it
can run on a schedule. To recover, the admin installs AgentHive again,
uploads the file, checks a preview and confirms. Agents that kept running
are **connected** again without a restart. Agents whose namespace is gone
are listed as **Not deployed** until someone starts them, with empty
volumes. The rule behind most of this note: **a
restore never deletes or restarts a running agent.**

## Contents

- [Goals and non-goals](#goals-and-non-goals)
- [Where things stand today](#where-things-stand-today)
- [Decisions](#decisions)
- [What a backup contains](#what-a-backup-contains)
- [The archive](#the-archive)
- [Making a backup](#making-a-backup)
- [Restoring](#restoring)
- [Connecting agents that kept running](#connecting-agents-that-kept-running)
- [Agents that are not deployed](#agents-that-are-not-deployed)
- [Versions](#versions)
- [API](#api)
- [UI](#ui)
- [Security model](#security-model)
- [Phasing](#phasing)
- [Verification](#verification)
- [Later ideas](#later-ideas)
- [Alternatives considered](#alternatives-considered)

## Goals and non-goals

Goals:

- **The cluster is lost:** install AgentHive on another cluster and get the
  configuration and the list of agents back.
- **Only the control plane is lost:** agents still run in their `hive-<id>`
  namespaces, and AgentHive manages them again after the restore.
- An admin can do both from the UI, without `kubectl` access to Secrets.

Non-goals:

- Agents' volumes (#703). Until that exists, a lost volume stays lost.
- Going back to an earlier configuration on a working install. It needs a
  merge and is a later phase *(maintainer)*.
- The Helm values file, and Secrets that an admin created for it (OIDC
  client, proxy secret, image pull Secrets). The admin keeps those.
- History: task output, image build history, agent metrics.

## Where things stand today

AgentHive has no database. Everything below is in its own namespace, plus
one volume for saved configs ([Storage](../reference/storage.md)). These
facts in the code shape the design:

1. **A re-created record can destroy its agent.** The API server drops
   `status` when an `AgentInstance` is created. Without `status.createdAt`,
   `Reconcile` (`internal/instances/reconcile.go`) takes the record for a
   create that never finished, and `applyCreate` removes what it finds in
   `hive-<id>` before it starts over: it uninstalls the Helm release and
   deletes the namespace. Reproduced on the test cluster (#990): the agent
   came back with empty volumes, and its data was lost.
2. **Without the `agenthive.io/request` annotation** the same record is
   handled as an edit instead: nothing is deleted, but the agent is rendered
   and applied again, which can restart it.
3. **A child agent without its parent is deleted.** `SweepChildInstances`
   removes unprotected children whose parent record doesn't exist. A restore
   that writes a child first, or skips its parent, would lose the child.
4. **An agent's own API key isn't repaired.** `ensureAgentHiveInstanceKey`
   only checks that the Secret `agenthive-access` exists in the agent's
   namespace. If the control plane has a different digest, or none, the
   agent gets `401` until someone rotates the key.
5. **Built-in objects carry their edit state.** An annotation and
   `status.seededHash` tell an admin's edit from the shipped version
   (`internal/crdseed`). Both must survive a restore, or an edited built-in
   could look unedited.
6. **Startup already repairs a lot.** It runs data migrations, adds missing
   built-ins, and creates missing name claims (`MigrateNameClaims`,
   `credentials.Manager.Migrate`) and signing keys.
7. **Deleting AgentHive's namespace isn't a clean loss.** While AgentHive
   still runs, deleting an `AgentInstance` tears the agent down. Once it has
   stopped, the `agenthive.io/teardown` finalizer keeps the namespace in
   `Terminating`. The recovery guide has to cover this case.

## Decisions

| # | Question | Decision |
|---|---|---|
| 1 | Credential values in a backup | **Yes, and the archive is always encrypted** *(maintainer)*. An exception to the write-only rule for secrets. |
| 2 | Encryption | **A passphrase** *(maintainer)*, in the [`age`](https://age-encryption.org) format. AgentHive never stores it. |
| 3 | Where backups go | **Download and upload in the UI, plus a command** that admins can schedule *(maintainer)*. No built-in S3 client. |
| 4 | Where you can restore | **An empty install**, next to agents that may still be running *(maintainer)*. |
| 5 | Agents without a namespace | **Restored, not started** *(maintainer)*. The agent's owner or an admin starts them, see decision 16. |
| 6 | Agent passwords | **Generated again when the namespace is lost** *(maintainer)*. Connected agents keep theirs, which are in their own namespace. |
| 7 | Signing keys and internal TLS | **Generated again** *(maintainer)*. See [the certificate gap](#the-certificate-gap). |
| 8 | Archive format | **Shared with #703** *(maintainer)*: same container, encryption and manifest. |
| 9 | What the archive stores | **The Kubernetes objects themselves, cleaned**, not a separate export format. The startup migrations that upgrade an install in place then also upgrade a restored one. |
| 10 | When agents are connected | **After a restart**, so that migrations and built-ins are in place first. |
| 11 | API keys | **Refused on all backup and restore routes**, whatever their scope. A script uses the command. |
| 12 | Agents' own keys (`agenthive-access`) | **Not in the backup.** AgentHive registers the key it finds in the agent's namespace, or issues one when the agent is created. |
| 13 | Admins and other users' credential values | **A full backup can be made in the UI** *(maintainer)*, although it lets an admin decrypt values that AgentHive doesn't show them today. A chart value turns this off. See [who can read the values](#who-can-read-the-values). |
| 14 | `auth.mode: none` | **UI backups leave out secret values** *(maintainer)*, because everyone who reaches the UI is an admin. The command can still make a full backup. |
| 15 | API keys revoked and users removed after the backup | **They come back with the restore** *(maintainer)*. The preview says so, with the backup's age, and offers **Leave out API keys**. |
| 16 | Who can start a restored agent | **Its owner or an admin** *(maintainer)*, as with **Start** today. Otherwise an admin would have to start every user's agents. |
| 17 | Storage classes that the cluster doesn't have | **The preview asks for a replacement** for each one *(maintainer)*. It applies only to agents that aren't deployed and to the fleet default. |

## What a backup contains

| Data | Objects | In the backup |
|---|---|---|
| Fleet settings | ConfigMap `agent-settings` | Yes |
| Definitions, templates, presets | `AgentCapability`, `AgentDefinition`, `AgentTemplate`, `EgressPreset` | Yes, with the annotations and `status.seededHash` that record edits |
| Custom skills, image recipes | ConfigMaps `agenthive-skill-<name>`, `agenthive-image-recipes` | Yes |
| Credentials | ConfigMap and Secret `credential-<id>` | Yes, same IDs. The Secret only with **Include secret values** |
| Local users | Secret named by `auth.local.usersSecret` | Password hashes, only with **Include secret values** |
| Known users | ConfigMap `agenthive-known-users` | Yes |
| Personal API keys | Secret `agenthive-key-<id>` (digest) | Only with **Include secret values** |
| Agents' own API keys | Secret `agenthive-key-<id>`, scope `instance` | No (decision 12) |
| Agents | `AgentInstance` | Spec and the status fields listed [below](#connecting-agents-that-kept-running) |
| Migration markers | ConfigMaps `agenthive-capability-migration`, `agenthive-opencode-seed-migration` | Yes: they describe the restored data |
| Saved configs | Files on the `agenthive-saved-configs` volume | Optional, off by default. They can contain logins and session history |
| Signing keys, internal TLS and its switch state, first admin password | `agenthive-session-key`, `agenthive-proxy-token-key`, `agenthive-internal-tls*`, `agenthive-initial-admin` | No: generated again, or no longer valid |
| Tasks, handoffs, build history, metrics | ConfigMaps `agenthive-task-*`, `agenthive-image-builds`, volume `agenthive-metrics` | No: history |
| Name claims, locks, pending passwords, leader lease | `agenthive-name-*`, `agenthive-credname-*`, `agenthive-pending-*`, Lease | No: created again at startup |

**One list in code.** A registry in a new package, `internal/backup`, has an
entry for each kind of object: included, left out with a reason, or secret.
Two checks keep it complete when features add state (webhooks in v0.8.5 add
`AgentWebhook` and its Secret):

- A unit test fails when a CRD in the chart has no entry.
- A backup lists every ConfigMap and Secret in the namespace that no entry
  matches and that looks like AgentHive's (an `agenthive-` name or the
  `managed-by` label). The names go into the manifest and the UI shows them
  as a warning. The release test requires this list to be empty.

**Cleaning.** Each object keeps its name, labels, spec or data, and an
allowlist of annotations and status fields. Everything tied to the old
cluster is dropped: `uid`, `resourceVersion`, `managedFields`, timestamps,
owner references and finalizers.

**Consistency.** A backup isn't a snapshot of one moment. Agents are read
first, then the credentials, skills and definitions they refer to. Something
an agent uses can't be deleted, so references stay valid. The backup checks
them anyway and lists broken ones in the manifest.

## The archive

```text
agenthive-backup-2026-12-13T1500Z.tar.gz.age
└── age, passphrase
    └── gzip
        └── tar
            ├── manifest.json
            ├── objects/AgentInstance/<id>.json
            ├── objects/ConfigMap/agent-settings.json
            ├── ...
            └── files/saved-configs/<id>.tar.gz     (optional)
```

```json
{
  "kind": "agenthive-control-plane",
  "formatVersion": 1,
  "dataVersion": 1,
  "agentHiveVersion": "v0.9.0",
  "createdAt": "2026-12-13T15:00:00Z",
  "namespace": "agenthive",
  "service": "agenthive",
  "authMode": "local",
  "includes": {"secretValues": true, "savedConfigs": false},
  "counts": {"AgentInstance": 14, "Credential": 9, "AgentTemplate": 5},
  "warnings": []
}
```

#703 can use the same container with another `kind`.

**Why `age`:** a small, maintained format with a Go library and a separate
command-line tool, so an admin can open a backup without AgentHive. It
encrypts as a stream, so saved configs don't have to fit in memory. It also
authenticates: a changed or cut-off file fails to decrypt, which a test with
`filippo.io/age` v1.4.0 confirmed.

**Memory.** With its default cost (work factor 18), one key derivation
needs 256 MiB. A small test that did three in a row peaked at 530 MB.
AgentHive's memory limit is 512 MiB. So:

- Backups use work factor **16** (64 MiB; the same test peaked at 194 MB).
- A restore refuses anything above 17, so a crafted file can't exhaust the
  memory.
- One derivation runs at a time.
- A lower cost makes guessing cheaper, so the passphrase must have at least
  16 characters. The UI offers to generate one.

## Making a backup

**In the UI,** the admin chooses the options, enters a passphrase twice (or
generates one) and downloads the file. The server keeps the passphrase in
memory only, for at most 60 seconds until the download starts. If something
fails midway, the server aborts the connection, so a partial file isn't
taken for a complete one.

**Include secret values** isn't available in the UI when `auth.mode` is
`none`, or when the chart value `backup.ui.secretValues` is `false` (the
default is `true`). The server enforces both, so the API refuses the option
too. The command isn't affected: it needs cluster access.

**With the command,** which is in the AgentHive image and writes the same
file:

```sh
agenthive backup --passphrase-file /secret/passphrase --output /work/backup.age
agenthive backup inspect --passphrase-file /secret/passphrase backup.age
```

`inspect` checks the whole file and prints the manifest, never secret
values. An admin can use it to test that a backup is readable.

The command reads Kubernetes directly, not the API, so it also works while
AgentHive is down. For a schedule, the docs give a Kubernetes CronJob with
two steps: the command writes the file to a shared temporary volume, then an
image the admin chose copies it out of the cluster.

- A chart value, `backup.serviceAccount.create`, adds a service account that
  can only **read** objects in AgentHive's namespace. The CronJob must not
  use AgentHive's own account, which can change every namespace.
- Only the first step gets the service account token and the passphrase. The
  copy step sees the encrypted file only.
- Saved configs need the saved-configs volume, which attaches to one node.
  The example shows the affinity this takes.

## Restoring

Restore works on an **empty install**: no agents, credentials, custom
skills, or templates and definitions other than the built-ins. Anything else
is refused, with the list of what was found.

1. **Upload.** The file is stored, still encrypted, in a hidden directory on
   the saved-configs volume. It's deleted after the restore, or after
   24 hours.
2. **Preview.** With the passphrase, AgentHive reads the whole file, checks
   it, and changes nothing. The preview shows:
   - counts per kind, the backup's age and version;
   - each agent: **will connect** (its namespace exists and carries its ID),
     **not deployed** (no namespace), or **conflict** (the namespace belongs
     to something else);
   - `hive-*` namespaces that the backup doesn't know: agents created after
     it was made. They keep running, unmanaged, and are never touched;
   - a warning that API keys revoked and users removed since the backup will
     work again, with the option **Leave out API keys**;
   - each storage class that this cluster doesn't have, with a choice of
     replacement. An agent's storage class can't be changed after it's
     created, so this is the moment to choose. Connected agents keep theirs;
   - other differences: missing runtime classes, another `auth.mode` (owners
     would no longer match and have to be moved), another namespace or
     service name.
3. **Confirm.** The admin confirms. The passphrase isn't asked again: the
   page sends the one it kept in memory from the upload step. AgentHive
   writes its state to a ConfigMap, `agenthive-restore`, and from then on:
   - every other changing request gets `503` with the reason;
   - the cleanup of child agents and agent keys is paused.
4. **Write the objects,** agents last and parents before their children. A
   built-in that the new install created is replaced by the backup's version.
   The markers are replaced too, so migrations run for the restored data and
   not for the empty install. If the backup has no secret values, its
   credentials are marked **Needs a value**, and the admin account of the new
   install is kept.
5. **Restart.** AgentHive exits and Kubernetes starts it again. The normal
   startup migrates the data and updates unedited built-ins.
6. **Connect** the agents, as described below, and resume the cleanups.
7. **Report:** the result for each object. It contains names and reasons
   only, and stays available until an admin dismisses it.

With local accounts, the admin signs in again after step 5, **with a password
from the backup**. The UI says this before the confirm button.

**After a failure** in step 4, the state stays "incomplete" across restarts
and the install stays blocked. The admin fixes the cause and confirms again
with the same file. Objects that already match are skipped. Agents can't be
harmed in this state, because their records are on hold.

## Connecting agents that kept running

### Records on hold

An `AgentInstance` is restored with the annotation
`agenthive.io/restored: pending`, in the same request that creates it, and
**without** the teardown finalizer. The controller does nothing with a record
on hold except connect it. Because the hold is part of the object, there's
no moment in which the controller sees an unprotected record, and the hold
survives a crash. Without the finalizer, deleting the record can't tear down
the agent.

After the restart, the controller handles each record on hold:

| Found | Action |
|---|---|
| `hive-<id>` exists with the label `agenthive.io/instance-id=<id>` | **Connect** |
| No such namespace | Set the annotation to `not-deployed` |
| The namespace is being deleted | Wait |
| The namespace exists with another or no ID | Stay on hold, with the reason in the agent's status |

**Connecting** writes the status from the backup, marks the current spec as
already applied, adds the finalizer and removes the hold, in that order.
Nothing is rendered, so no pod restarts. From the backup's status it uses
only what can't be observed: `createdAt`, `updatedAt`, `sandboxNamespace`,
`appliedCustomSkills`, `renderedWith`, `buildkitCertExpires`,
`buildkitIsolation`, the task results and `observedTaskRun`. The phase,
messages and conditions are observed from the cluster again.

**The agent's own API key.** If the agent has AgentHive access, AgentHive
reads the key from the Secret in the agent's namespace, computes its digest
and registers that. The agent keeps its key and its pod. The value is never
logged or returned.

**The agent may be newer than the backup.** If its Helm release was deployed
after the record was last updated, the agent was edited after the backup was
made. It's connected as it is, and marked **Settings may be out of date**.
The next edit applies the restored settings, so the owner should check them
first.

**Credentials without a value.** Connected agents keep working with the copies
in their own namespace. An edit, update or start copies credentials from the
library again, so it must be refused while one of the agent's credentials
**Needs a value**. Otherwise it would replace a working key with an empty one.

**What does change.** As at every startup, AgentHive applies the fleet's
network policies and publishes its CA to the agents' namespaces, now from the
restored settings. Neither restarts a pod. Both skip records on hold.

**A task that was running** continues in the pod, but its request and output
objects are gone. It's shown as interrupted.

### The certificate gap

A new install has a new internal CA. Connected agents trust the old one
until AgentHive has published the new one to their namespaces, which it does
at startup, and Kubernetes has updated the file in the pod. Until then, their
HTTPS calls to AgentHive fail. A program that read the old file at its start
fails until it restarts.

Kubernetes usually updates such a file within one to two minutes; this has to
be measured. The overlap proposed in #684 helps when AgentHive still has the
old CA's private key. Here the key is lost, so a short gap remains. The report
tells the admin about it. Restoring on another cluster has no gap.

### Records restored with `kubectl`

Fact 1 above also affects anyone who re-creates records with `kubectl`,
without this feature. #990 fixes that on its own and ships first: **the
controller adopts the existing namespace** *(maintainer)* instead of cleaning
it up.

- **When:** the record was never initialized, and its namespace exists, isn't
  being deleted and carries the record's ID. Only the controller creates
  agent namespaces, and only after it has initialized the record. So such a
  namespace can't come from that record's own create.
- **What happens:** the record gets the status of an existing agent and takes
  the normal update path. The volumes and their data are kept. The settings
  in the record are applied again, **which can restart the agent**.
- The controller logs the adoption and records it as an event or condition,
  so that an admin can see it.

Adopting isn't the same as **connecting**. A restore from a backup file puts
its records on hold, so they never reach this path, and connecting applies
nothing and restarts nothing.

## Agents that are not deployed

A new phase, **Not deployed**: "Restored from a backup. Its volumes were not
restored." The agent has a record and a name, and nothing in the cluster.

- **Start**, for the owner or an admin, runs the normal create: a new namespace, empty volumes, the
  repositories cloned again, new passwords and a new agent key. For a task
  agent it runs the task again, and the button says so.
- If the agent was created from a saved config that isn't in the install,
  **Start** says so and creates it without one.
- **Edit** saves the settings without applying them, for example to fix a
  runtime class or a hostname.
- **Delete** removes the record only.
- Everything that walks over all agents has to skip these: network policy
  and egress updates, **Update all**, usage, and the live status cache.

When #703 exists, **Start** is where it offers to fill the volumes.

## Versions

- `formatVersion` describes the archive, `dataVersion` the stored objects.
  Both are plain numbers in the code. `dataVersion` goes up when a release
  changes stored data in a way that older versions can't read. Comparing
  numbers also works for development builds, which have no release version.
- A backup with a higher number than the install supports is **refused**
  before any change.
- An older backup is accepted as long as the install still has the
  migrations for it. A release that removes a migration raises the lowest
  supported `dataVersion`, and its upgrade notes say so.

## API

All routes are for admins with a sign-in, not for API keys.

| Route | Purpose |
|---|---|
| `POST /api/backups` | Options and passphrase. Returns a download link that works once, for the same user, within 60 seconds |
| `GET /api/backups/{id}/download` | The file, streamed |
| `POST /api/restores` | Upload the file; returns an ID |
| `POST /api/restores/{id}/preview` | Passphrase and options; returns the plan |
| `POST /api/restores/{id}/apply` | Passphrase, options and the plan's checksum. Returns `202`, or `409` if the cluster changed since the preview |
| `GET /api/restores/{id}` | Progress and report |
| `DELETE /api/restores/{id}` | Discard an upload, or dismiss a report |

The passphrase is always in a request body, never in a URL or header.

Both backup routes and all changing restore routes write an audit line with
`sensitive: true`. The command writes one to its own log.

## UI

A **Backup and restore** tile in Settings, for admins:

- **Back up:** the two options with what they mean, the passphrase with
  **Generate**, and a clear warning that a lost passphrase makes the backup
  useless. Any warnings from the backup are shown after the download.
- **Restore:** upload, passphrase, preview, confirm, report. On an install
  that isn't empty it explains why it's unavailable.
- While a restore runs or is incomplete, a banner for everyone.
- In the agents table: the **Not deployed** phase, and a filter for it.

Mockups come before the UI work, as for earlier features.

## Security model

| Who | Can | Can't |
|---|---|---|
| Someone who finds a backup file | Try to guess the passphrase offline | Read or change anything without it |
| An AgentHive admin | Read every credential value in a backup they made, unless `backup.ui.secretValues` is `false` | Do it without an audit line |
| A user, or any API key | Nothing here | Make, download or restore a backup |
| The copy step of a scheduled backup | See the encrypted file | Reach Kubernetes or the passphrase |
| Someone with a crafted backup file | Nothing without an admin who enters its passphrase | Use more memory than allowed, or write kinds outside the registry |

### Who can read the values

Today an admin can't read another user's personal credential, or even attach
it to an agent. A full backup changes that: whoever makes it picks the
passphrase, so they can decrypt every value in it. So can anyone who takes
over an admin's session.

This is accepted because recovery needs the values: without them, every user
has to enter every credential again. Anyone who can read Secrets in
AgentHive's namespace can read them already. Where AgentHive admins must not
see users' credentials, set `backup.ui.secretValues: false`. Full backups
then need the command, and therefore cluster access. The security reference
has to say this plainly.

### Other rules

- **A restore trusts its file.** Restored definitions and records decide
  which images run and with which rights. The preview shows edited and
  custom definitions by name.
- Only kinds in the registry are written, only into AgentHive's namespace,
  and only under names that match their entry.
- Secret values never appear in the manifest, preview, report, errors or
  logs. Temporary files on disk are always encrypted.

## Phasing

Each phase gets its own child issue of #985:

0. **Adopt** the namespace of a record that was re-created with `kubectl`
   (#990). Small, independent, and planned for v0.8.5.
1. **Archive and command** (#993): the registry, `agenthive backup`,
   `inspect`, the read-only service account and the CronJob example.
2. **Restore engine** (#994): hold, connect, **Not deployed**, the paused
   cleanups, resuming after a failure.
3. **API** (#995) and audit.
4. **UI** (#996), after mockups.
5. **Docs and release test** (#997): a recovery guide for both cases
   (including a control-plane namespace stuck in `Terminating`), the security
   and storage reference, the OpenAPI spec, and a row in the
   [release matrix](../release-testing.md).

Phase 1 is useful alone: scheduled backups can start before restore exists.

## Verification

On the test cluster, and a second one for the first case:

1. **Another cluster.** Back up an install with local users, every kind of
   credential, edited and custom definitions, a template, presets, skills, a
   parent with children, and a stopped agent. Restore it elsewhere and compare
   every object. Sign in with an old password, use an old API key, start an
   agent.
2. **Lost control plane.** With agents running, stop AgentHive, remove the
   finalizers, delete its namespace, install again and restore. Pod UIDs and
   volumes must be the same before and after. A parent agent can create a
   child again. Measure the certificate gap.
3. **Interrupted.** Kill the pod during step 4, then finish the restore.
   No agent namespace is touched.
4. **No secret values.** Restore such a backup next to running agents: they
   keep their credentials, and an edit is refused until the value is entered.
5. **Newer agents.** Edit one agent and create another after the backup. The
   first is marked, the second is listed as unknown, and both keep running.
6. **Refusals:** a wrong passphrase, a cut-off file, a newer `dataVersion`, an
   install that isn't empty, a user, an API key. With `auth.mode: none`, and
   with `backup.ui.secretValues: false`, the API refuses a backup with secret
   values.
7. **Restore choices.** Restore with a storage class that the cluster doesn't
   have and pick a replacement. Restore with **Leave out API keys**: an old
   key is refused. An owner who isn't an admin starts their restored agent.
8. **Secrets.** Search the logs, API responses and the disk for known secret
   values. Run a backup and a restore at the default memory limit.

## Later ideas

- Restore over a working install, with a comparison per object.
- Public-key encryption, so that a scheduled backup can't be read with what's
  stored in the cluster.
- A restore command, for recovery without the UI.
- Starting many restored agents at once.
- Taking over unknown agents, using the values in their Helm release.
- A warning when the last backup is too old.

## Alternatives considered

- **`kubectl get -o yaml` and `kubectl apply`.** Can delete running agents
  until #990 is fixed (fact 1), can restart them after that, and leaves
  Secrets in plain text.
- **Velero or an etcd snapshot.** Good for a whole cluster, and the docs
  should mention them. Both need cluster-level access, and restored records
  hit fact 1 unless the tool also restores `status`.
- **A separate export format** (JSON per feature, like the API's). Readable,
  but every feature would need an export, an import and migrations of its
  own. Raw objects get the existing migrations for free.
- **Restoring through the normal API.** It would give every object a new ID,
  which breaks the references and the link to running agents.
- **Pausing the whole controller** with a flag instead of a hold per record.
  Simpler, but one crash or a missed check would expose every record at once.
- **Restoring the old CA and signing keys.** It would close the certificate
  gap, but carries private keys in every backup. Not chosen *(maintainer)*.
