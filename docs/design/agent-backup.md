# Design note: backing up and restoring an agent

Status: **agreed** with the maintainer on 2026-12-16 (issue #703, v0.9.0).
Decisions marked *(maintainer)* were made explicitly; the others were
proposed in this note. No code exists yet; the work is split into the phases
under [Phasing](#phasing).

**Conclusion:** the owner of an agent downloads **one encrypted file** with
the agent's settings and the contents of its volumes. AgentHive stops the
agent while it writes the file and starts it again when the download ends.
The file can be uploaded later to **roll the agent back**, or to create a
**new agent** from it, on the same install or another one. AgentHive keeps
no copy: the file on the owner's disk is the only backup. The format is the
one in [the control-plane backup](backup-restore.md#the-archive), with
another `kind`.

## Contents

- [Goals and non-goals](#goals-and-non-goals)
- [Where things stand today](#where-things-stand-today)
- [Decisions](#decisions)
- [What a backup contains](#what-a-backup-contains)
- [The file](#the-file)
- [Making a backup](#making-a-backup)
- [Restoring](#restoring)
- [Moving the data](#moving-the-data)
- [Agents restored from a control-plane backup](#agents-restored-from-a-control-plane-backup)
- [API](#api)
- [UI](#ui)
- [Security model](#security-model)
- [Limits and risks](#limits-and-risks)
- [Phasing](#phasing)
- [Verification](#verification)
- [Later ideas](#later-ideas)
- [Alternatives considered](#alternatives-considered)

## Goals and non-goals

Goals, from the issue:

1. **Delete an agent and bring it back later** as it was, with its history,
   logins and checked-out work.
2. **Take a safety copy** before a risky change, and roll back to it.
3. **Move an agent** to another AgentHive install or cluster.

And from #985: an agent restored from a control-plane backup as **Not
deployed** can get its data back from a file.

Non-goals for now:

- Storage inside the cluster or in object storage (S3). Only download and
  upload *(maintainer)*.
- Scheduled backups, and backups before an AgentHive upgrade.
- Task agents. Their volumes live only for one run.
- A parent together with its children in one file.
- The images in an agent's registry capability.
- Copying a running agent without stopping it *(maintainer)*.

## Where things stand today

1. **Volumes.** A persistent agent has three Kubernetes PVCs in its
   namespace `hive-<id>`: `config` (1 GiB by default), `data` (5 GiB) and
   `workspace` (20 GiB). They are standalone, Helm-managed PVCs (#548), and
   the spec can point each role at another claim name
   (`VolumeClaimNames`, `persistence.<role>.claimName`). The code-server
   capability adds `<release>-code-server-data` in the same namespace; its
   name has no such override yet. The BuildKit cache is a cache. The
   registry capability stores images in a namespace of its own.
2. **Saved configs** (`internal/instances/configsave.go`) copy only the
   `config` volume. AgentHive runs BusyBox `tar` in the running agent's
   container and reads its output through the Kubernetes API (`exec`), then
   stores it, unencrypted, on its own 5 GiB volume. Restoring creates the
   PVC first and fills it with a helper pod that runs the tools image as
   uid 1000. A saved config is a seed for new agents, not a backup.
3. **Retain volumes on delete** (`volumeRetentionPolicy: retain`) keeps the
   disks as `Released` volumes when an agent is deleted. Nothing in
   AgentHive can attach them to an agent again.
4. **Snapshots** need a CSI driver with a `VolumeSnapshotClass`. The test
   cluster has the snapshot CRDs but no class, and its NFS storage can't
   take snapshots. Many small clusters are the same.
5. **AgentHive's HTTP server** sets only `ReadHeaderTimeout`, so long
   uploads and downloads aren't cut off by AgentHive itself. Ingress
   controllers usually limit both: ingress-nginx allows a 1 MiB body and a
   60-second read by default.
6. **The network between an agent's namespace and AgentHive.** Every agent
   namespace has AgentHive's CA in the `agenthive-ca` ConfigMap, and the
   tools image has `curl`. In-cluster HTTPS (port 8443) is on by default
   (`tls.internal.enabled`). When egress rules are on, an agent namespace
   denies all egress except what AgentHive allows. When AgentHive's own
   network policy is on (`auth.networkPolicy`), port 8443 accepts only
   namespaces with AgentHive access or the docs skill.

## Decisions

| # | Question | Decision |
|---|---|---|
| 1 | Mechanism | **`tar`** *(maintainer)*, run in a helper pod in the agent's namespace. No CSI snapshots. |
| 2 | Where backups go | **Download and upload only** *(maintainer)*. AgentHive streams the file and keeps no copy. |
| 3 | A running agent | **Stopped for the backup** *(maintainer)* and started again afterwards. |
| 4 | Restoring | **Both** *(maintainer)*: roll back an existing agent, or create a new agent from the file. |
| 5 | Volumes | `config`, `data`, `workspace`, code-server data. Each can be left out. Never the BuildKit cache or registry images. |
| 6 | Agent kinds | Persistent agents only. |
| 7 | Credentials | **References by ID, never values.** A restore asks for a replacement for each one that can't be attached. |
| 8 | Encryption | **Always**, with a passphrase, as in #985: `age`, work factor 16, at least 16 characters. |
| 9 | Who | The agent's **owner and admins**. Personal API keys too, so scripts can back up before risky work. Agents' own keys can't. |
| 10 | Saved configs | **Stay a separate feature.** No migration. |
| 11 | Children and parents | A child is backed up like any agent and restored **without** its parent link. A parent's file doesn't include its children. |
| 12 | Agent's own key, passwords, URLs | **Not in the file.** A new agent gets new ones. A rollback keeps the agent's current ones. |
| 13 | How the data moves | **A direct connection** *(maintainer)*: the helper pod streams to and from AgentHive's in-cluster HTTPS port with a one-time token. The Kubernetes API (`exec`) is only the fallback. See [Moving the data](#moving-the-data). |

## What a backup contains

| Part | In the file |
|---|---|
| The agent's settings | Its `AgentInstance` spec, cleaned as in #985: name, display name, owner, agent type, definition, image, resources, capabilities and their settings, repositories, environment, credential references, volume sizes, retention |
| `config`, `data`, `workspace` | Yes, each can be left out |
| Code-server data | Yes, when the agent has code-server. Can be left out |
| BuildKit cache, registry images | No |
| Credential values | No: references by ID only (decision 7). Logins **inside** the volumes are in the file, which is why it's always encrypted |
| The agent's API key, passwords, internal URLs | No |
| Task output and history | No |

## The file

The same container as [the control-plane backup](backup-restore.md#the-archive):
`age` with a passphrase, then gzip, then tar. Only `kind` and the content
differ.

```text
api-dev-2026-12-16T1500Z.agent.tar.gz.age
└── age, passphrase
    └── gzip
        └── tar
            ├── manifest.json
            ├── objects/AgentInstance/<id>.json
            ├── volumes/config/...
            ├── volumes/data/...
            ├── volumes/workspace/...
            └── volumes/code-server-data/...
```

```json
{
  "kind": "agenthive-agent",
  "formatVersion": 1,
  "dataVersion": 1,
  "agentHiveVersion": "v0.9.0",
  "createdAt": "2026-12-16T15:00:00Z",
  "agent": {"id": "9fxl9hvk7nhn", "name": "api-dev", "agentType": "claude"},
  "volumes": {
    "config": {"usedBytes": 41943040, "size": "1Gi"},
    "workspace": {"usedBytes": 6442450944, "size": "20Gi"}
  },
  "leftOut": ["data"],
  "warnings": []
}
```

- **The volumes are entries of the outer tar,** under `volumes/<role>/`, not
  a tar inside the tar. A tar entry needs its size before its data, so a
  nested tar of unknown size couldn't be streamed. AgentHive reads the
  helper pod's tar stream entry by entry and writes each entry again with
  the prefix.
- **The manifest and the record come first** and are limited to 256 KiB
  together. A preview needs only the start of the file (see
  [Restoring](#restoring)).
- `usedBytes` comes from `du` in the helper pod before the copy starts. The
  UI uses it for the size and time estimate, and the restore uses it to
  check volume sizes.
- The file name has the agent's name and the time, and the double extension
  says what's inside. An admin can open it without AgentHive:
  `age -d api-dev-….age | tar -tz`.

## Making a backup

1. **Options.** The owner chooses the volumes and enters a passphrase twice,
   or generates one. AgentHive returns a download link that works once, for
   the same user, within 60 seconds, as in #985.
2. **Stop.** When the download starts, AgentHive stops the agent the normal
   way. An agent that was already stopped stays stopped. A backup is
   refused while a task runs on the agent, while a restore or another
   backup runs for it, or while the agent isn't in a state that **Stop**
   accepts.
3. **Copy.** A helper pod in the agent's namespace mounts the chosen
   volumes read-only and runs `tar` over them, as uid 1000 with the agent's
   `fsGroup`, like the saved-config restore pod. It sends the stream
   straight to AgentHive ([Moving the data](#moving-the-data)). AgentHive
   adds the manifest and the record in front, compresses, encrypts and sends
   it to the browser. Nothing is written to AgentHive's disk.
4. **Start.** When the stream ends, fails, or the browser goes away,
   AgentHive deletes the helper pod and starts the agent again, if it was
   running before. The agent's status shows **Backing up** for the whole
   time.

**The agent is down for the whole download.** That's the cost of not
storing a copy: the copy is as fast as the slowest link between the agent's
volume, AgentHive and the browser. For example, 6 GiB at 50 Mbit/s takes
about 17 minutes. The dialog shows the size and an estimate before the
owner confirms. A script with `curl` on a fast link is the way to back up a
large agent.

**A failure midway** aborts the connection, so a cut-off file isn't taken
for a complete one. `age` also refuses to decrypt a cut-off file.

**Limits.** One backup or restore per agent at a time, and at most two
copies across the fleet at once. The others get `409` or `429` with the
reason. The limit bounds the load on AgentHive and on the cluster's network.

## Restoring

Both kinds of restore have the same three steps.

1. **Preview.** The browser sends only the **first 1 MiB** of the file
   (`File.slice`) with the passphrase. AgentHive decrypts the start, reads
   the manifest and the record, and changes nothing. The preview shows:
   - the agent's name, type, age of the backup, and the volumes in the file
     with their sizes;
   - each credential that this user can't attach on this install, with a
     choice: a replacement or leave it out;
   - capabilities this install doesn't have: they're left out;
   - a definition or agent type this install doesn't have: the restore is
     refused, because the agent couldn't run;
   - each volume whose data is larger than its size: the size is raised in
     the preview;
   - for a rollback, the settings that differ from the agent's current
     ones.
2. **Confirm.** The browser uploads the whole file, with the passphrase and
   the choices from the preview, and the checksum of the preview. If the
   agent changed since the preview, the restore is refused with `409`.
3. **Fill the volumes.** AgentHive decrypts the upload as it arrives. A
   helper pod with the new volumes fetches one volume at a time from
   AgentHive, in the order of the file, and unpacks it ([Moving the
   data](#moving-the-data)). Nothing is written to AgentHive's disk.

**Checking each entry.** AgentHive checks every tar entry before it goes to
the helper pod: names relative and without `..`, only files, directories,
symbolic and hard links, and links that point inside their own volume.
Each volume gets its own `tar -x` in its own directory. A crafted file can
only write into the volumes of the agent it's restored to, which the
uploader can do from that agent's terminal anyway.

### New agent from a backup file

- It goes through the **normal create**, with the record's settings and the
  preview's choices, and the same checks: name, quota, definitions,
  credentials. Name collisions are found by the existing precheck before
  the upload starts.
- It gets a **new ID**, namespace, passwords, URLs and agent key. The
  original name is used if it's free; otherwise the user picks one.
- The uploader becomes the owner. An admin can use **Change owner**
  afterwards.
- AgentHive creates the PVCs first, fills them, then installs the agent, as
  the saved-config restore does today. Repositories aren't cloned again: the
  workspace already has them.
- If the upload fails, the agent is deleted like any failed create.
- A parent link and a webhook link aren't restored (decision 11).

### Roll back an existing agent

- The agent keeps its ID, namespace, URLs, passwords and key.
- **Also restore the agent's settings** is on by default. The preview lists
  the settings that change. Off, only the volumes change.
- **The old volumes stay until the new ones work.** AgentHive creates new
  PVCs (`<release>-<role>-r<n>`), fills them while the agent keeps running,
  then stops the agent, points it at the new claims through
  `VolumeClaimNames`, and starts it. When the agent is running, the old
  PVCs are deleted. If anything fails before the switch, the new PVCs are
  deleted and the agent is untouched. This needs room for both sets for a
  while; when the namespace quota or the storage can't take it, the
  restore is refused before it starts.
- The code-server data claim needs the same override as the three roles
  (fact 1). The restore phase adds it.
- Volumes left out of the file keep their current data.

## Moving the data

The helper pod and AgentHive are in different namespaces, so the volumes'
contents have to cross the network. **By default they go over a direct
connection** *(maintainer)*, not through the Kubernetes API: a 20 GiB copy
through the API server would load the cluster's control plane, which on a
small cluster is one machine, and would likely be slow.

- **The helper pod always connects to AgentHive**, never the other way, on
  AgentHive's in-cluster HTTPS port, and checks it with the CA that is
  already in its namespace. A backup is one `tar -c … | curl -T -` upload to
  AgentHive. A restore is one `curl … | tar -x` download per volume.
- **A one-time token** for each transfer: 256 random bits, in a Kubernetes
  Secret that AgentHive creates next to the helper pod and mounts into it.
  It's valid for that one transfer only, and stops working when the
  transfer ends or when AgentHive switches to the fallback. AgentHive
  compares it in constant time and never logs it.
- **Its own routes**, served only on the in-cluster HTTPS port, not on the
  public one: `PUT /internal/transfers/{id}` for a backup and
  `GET /internal/transfers/{id}/volumes/{role}` for a restore. They accept
  only the token, never a sign-in or an API key. The route-inventory tests
  list them as internal.
- **Network rules for the time of the transfer.** The helper pod carries the
  label `agenthive.io/transfer: "true"`. AgentHive adds an egress rule in
  the agent's namespace that lets only those pods reach AgentHive on its
  in-cluster port, and removes it with the pod. The chart's network policy
  for AgentHive accepts the same pods from agent namespaces on that port.
  With Cilium, the same rule goes into the Cilium policy.
- **The fallback is the Kubernetes API** (`exec`, as saved configs do
  today). It's used when in-cluster HTTPS is turned off, or when the helper
  pod hasn't connected within 30 seconds, for example because a network
  plugin or an admin's own policy blocks it. AgentHive says which path it
  used in the agent's status and the log, and why.

## Agents restored from a control-plane backup

#985 restores agents whose namespace is gone as **Not deployed**. Their
**Start** asks: **Start with empty volumes**, or **Fill the volumes from a
backup file**. The second is a restore into that record, with its existing
ID and settings: the file's settings are shown in the preview but not
applied unless the owner asks.

## API

Proposed; the API child issue settles the names.

| Route | Purpose |
|---|---|
| `POST /api/instances/{id}/backups` | Options and passphrase. Returns a download link that works once, for the same user, within 60 seconds, and the size estimate |
| `GET /api/instance-backups/{token}` | The file, streamed. Stops the agent while it runs |
| `POST /api/instance-restores/preview` | Multipart: options and passphrase, then the start of the file. Returns the plan and its checksum |
| `POST /api/instances/restore` | Multipart: options, passphrase, plan checksum, then the file. Creates a new agent |
| `POST /api/instances/{id}/restore` | Multipart, the same. Rolls the agent back, or fills a **Not deployed** agent |

- The passphrase is always in a request body, never in a URL or header.
- The options part comes before the file part, so AgentHive can check
  everything before it reads the data.
- Progress is in the agent's status, as provisioning steps, so a client can
  poll `GET /api/instances/{id}`.
- Owner and admins with a sign-in, and personal API keys. Agents' own keys
  are refused (decision 9).
- Every route writes an audit line with `sensitive: true`.

## UI

Mockups first, in `docs/design/703/`, agreed before the UI work.

- **Agent page:** **Back up** opens a dialog with the volumes, the size and
  the expected downtime, the passphrase with **Generate**, and a warning
  that a lost passphrase makes the file useless. **Restore from backup**
  opens upload, passphrase, preview, confirm, progress.
- **New instance:** a **From a backup file** entry that leads to the same
  upload and preview, then the create dialog with the settings filled in.
- **Not deployed agents (#985):** **Start** offers both choices above.
- While a backup runs, the agent shows **Backing up** and its terminal,
  browser and IDE tabs say why they're unavailable.

## Security model

| Who | Can | Can't |
|---|---|---|
| Someone who finds a file | Try to guess the passphrase offline | Read or change anything without it |
| The agent's owner | Back up and restore their own agents | Attach a credential they can't attach today, through a restore |
| An admin | Back up and restore any agent, and read its volumes through the file | Do it without an audit line |
| An agent's own key | Nothing here | Back up or restore any agent, its own included |
| Someone with a crafted file | Write into the volumes of the agent it's restored to | Write outside them, or use more memory than allowed |
| A pod in an agent's namespace | Nothing without the transfer's token | Reach the transfer routes (the network rule admits only helper pods), or use a token for another transfer or after it ends |

- **An admin can read every agent's volumes through a backup.** Admins can
  already open every agent's terminal, so this doesn't add access, but the
  security reference should say it.
- **Credentials aren't round-tripped.** The file holds IDs. A restore checks
  each one with the normal attach rules, so a file from another user can't
  give the uploader someone else's key.
- **Volumes contain logins** (agent sessions, `gh` tokens, cloud CLIs).
  That's why the file is always encrypted, unlike saved configs on
  AgentHive's volume.
- `age` with work factor 16 and the 17 cap on restore, one key derivation
  at a time, as in #985.

## Limits and risks

- **The direct connection needs network rules** in the agent's namespace
  and for AgentHive. A network plugin that ignores the rule, or an admin's
  own deny policy, makes the transfer fall back to the slower Kubernetes
  API. The install docs say which traffic to allow.
- **Ingress limits.** Admins have to raise the body size and timeouts for
  AgentHive's hostname (for ingress-nginx, `proxy-body-size: "0"` and
  `proxy-read-timeout`/`proxy-send-timeout`). The install docs say so, and
  the preview warns when an upload is cut off at the ingress.
- **BusyBox `tar`** in the tools image keeps permissions, links and long
  names, but not extended attributes or ACLs. Files that uid 1000 can't
  read fail the backup, with the same advice as saved configs.
- **Downtime** grows with the file size and the user's link (see [Making a
  backup](#making-a-backup)).

## Phasing

Each phase has a child issue of #703:

1. **Backup** (#1076): the helper pod, the direct connection with its token,
   network rules and fallback, stop and start, the stream and the file, the
   two backup routes, audit. It shares the archive and `age` code with #993:
   whichever lands first creates it in `internal/backup`.
2. **Restore** (#1077): preview, new agent, rollback with new PVCs and the switch,
   the code-server claim override, credential replacements, entry checks.
   **Not deployed** agents once #994 has them.
3. **UI** (#1078), after mockups.
4. **Docs and release test** (#1079): `docs/use/agent-page.md`, `docs/use/agents.md`,
   `docs/use/create-edit-agent.md`, the ingress settings in
   `docs/admin/install.md`, `docs/reference/security.md`,
   `docs/reference/storage.md`, the API guide and spec, and a row in the
   [release matrix](../release-testing.md).

## Verification

On the test cluster, and a second install for the move:

1. **Round trip.** Back up an agent with code-server, files in every volume,
   symbolic links and a checked-out repository. Create a new agent from the
   file and compare the file trees and permissions.
2. **Rollback.** Back up, change files and settings, roll back: files and
   settings match the backup, the URLs and key are the same.
3. **Failed rollback.** Cut the upload off midway: the agent still has its
   current volumes and runs.
4. **Downtime.** A running agent is stopped during the download and runs
   again afterwards; a stopped one stays stopped; closing the browser midway
   starts it again.
5. **Another install.** Restore on the second install with a credential that
   doesn't exist there and pick a replacement.
6. **Refusals:** wrong passphrase, cut-off file, newer `dataVersion`, a
   missing definition, a user who isn't the owner, an agent's own key, a
   second backup of the same agent, a task running.
7. **Crafted file:** entries with `..`, absolute paths and links out of the
   volume are refused.
8. **Size:** back up and restore a 10 GiB workspace at the default memory
   limit, over the direct connection and over the fallback, and write down
   the throughput of both.
9. **Network rules:** with egress rules and AgentHive's network policy on,
   the direct connection works; another pod in the agent's namespace can't
   reach the transfer routes, and an old token is refused. With in-cluster
   HTTPS off, the fallback is used and the status says so.

## Later ideas

- A place to keep backups: a volume in the cluster, or S3-compatible
  storage. Then also schedules and a list of backups per agent.
- Backups without downtime, with CSI snapshots where the storage supports
  them.
- Registry images, task agents, a parent with its children.
- A backup before an AgentHive upgrade.

## Alternatives considered

- **CSI snapshots.** Fast and consistent, but only on some storage, and a
  snapshot stays in the same storage system: no help when the cluster or
  the storage is lost, and it can't be downloaded. Not chosen
  *(maintainer)*.
- **A backups volume in AgentHive's namespace, or S3.** Faster rollbacks
  and no downtime tied to the download, but a volume is lost with the
  control-plane namespace, and S3 is a new client and credentials to
  manage. Later *(maintainer)*.
- **The Kubernetes API (`exec`) as the default path**, as saved configs do.
  No network rules and no token, but every byte passes through the API
  server. Kept only as the fallback *(maintainer)*.
- **AgentHive connecting to the helper pod.** Needs an ingress rule and a
  listening port in the agent's namespace. Connecting out from the helper
  pod works with the egress rule alone and reuses the CA that's already
  there.
- **Copying a running agent** through `exec` in its container, like saved
  configs. No downtime, but the copy can be inconsistent, and volumes that
  aren't mounted in the agent's container (code-server data) are missed.
  Not chosen *(maintainer)*.
- **Overwriting the volumes in place** on a rollback. Needs no extra room,
  but a failure midway leaves the agent with half its data. The new-PVC
  switch costs room for a while and can't harm the agent.
- **Restic or Kopia.** Incremental and deduplicated, but they need a
  repository to keep the data in, which decision 2 rules out for now.
- **Folding saved configs into backups.** One feature instead of two, but a
  saved config is a reusable seed for other agents and stored in the
  install; a backup is one agent's data in a file. Kept apart.
