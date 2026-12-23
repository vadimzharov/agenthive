# Design note: `agenthive-access`, agents that create agents

Status: **approved** by the maintainer on 2026-11-29 (tracking issue
#186). Decisions were taken with the maintainer in the design session
on 2026-11-29; decision 18 (where the agent looks things up) was added
on 2026-11-30; decisions 19 and 20 (volume retention and saved configs
for children) on 2026-12-04, when the note was also re-checked against
v0.7.0. Implementation is split into the sub-issues listed under
[Phasing](#phasing).

**Conclusion:** a new **core** capability, `agenthive-access`, gives an
agent an **instance API key** (`ahk_…`, the #288 key format) and the URL
of the AgentHive it runs in, plus a generic built-in skill that explains
how to use them. The key acts for the agent's **owner**, but only on the
agent's own **children**: it can create task or persistent agents, run
and follow tasks on them, read their output and delete them, and list
the names of the owner's credentials, repositories and skills so it can
attach them. It can't see or touch anything else. Children are linked to
their parent (`parentId`), are limited in number per parent, never get
`agenthive-access` themselves, are deleted with the parent, and finished
child tasks are deleted after 24 hours. The key has no expiry; it lives
exactly as long as the capability is enabled on that agent.

The intended pattern is an **orchestrator**: an agent with little access
of its own (no repo credentials, no buildkit) that plans work and creates
fully equipped workers to do it. A later phase locks what an orchestrator
can create to admin- or user-defined **Agent Templates** (#105), which is
also how the credentials and other artefacts it may hand out get locked
down.

## Contents

- [Goals and non-goals](#goals-and-non-goals)
- [Where things stand today](#where-things-stand-today)
- [Decisions](#decisions)
- [The capability](#the-capability)
- [The instance API key](#the-instance-api-key)
- [What the key may do: the `instance` scope](#what-the-key-may-do-the-instance-scope)
- [Children: lineage, limits, cleanup](#children-lineage-limits-cleanup)
- [Network path](#network-path)
- [The built-in skill](#the-built-in-skill)
- [Audit](#audit)
- [UI](#ui)
- [Security model](#security-model)
- [Lock orchestrators to Agent Templates (#464)](#lock-orchestrators-to-agent-templates-464)
- [Phasing](#phasing)
- [Acceptance](#acceptance)
- [Open questions](#open-questions)
- [Alternatives considered](#alternatives-considered)

## Goals and non-goals

Goals:

- An agent can drive AgentHive's own API from inside its pod, with a
  credential AgentHive issues and revokes, without an admin wiring up
  cluster access or a personal API key by hand.
- The agent can never do more than its owner could, and by default far
  less: only its own children.
- Runaway spawning is bounded per parent (and per owner once #187 lands).
- Everything an agent creates is visibly linked to it and cleaned up
  with it.

Non-goals (for this issue):

- Project-specific workflows (e.g. the `agenthive-issue-orchestrator`
  custom skill). The built-in skill is generic; workflows stay custom
  skills.
- Agent-to-agent messaging beyond "create, run a task, read its
  output" (#103).
- Per-user quotas (#187). Children will count against them once they
  exist; this issue doesn't wait for them *(decided)*.

## Where things stand today

- **Auth and ownership (#111)** are in: `auth.mode` `local`, `oidc` or `proxy`,
  admin and user roles, every instance has an `owner`, users see only
  their own instances (`docs/design/multi-user.md`).
- **API keys (#268, PR #288):** `Authorization: Bearer ahk_<id>_<secret>`,
  one Secret per key in AgentHive's namespace holding a SHA-256 hash,
  scopes `full` and `read-only` (`internal/apiserver/scope.go`), expiry of
  at most 90 days, at most 10 keys per user. Keys are refused under
  `auth.mode: none` (`ownerValidForMode`).
- **Tasks:** task-mode agents (`mode: task`, `taskInstructions`,
  `taskStatus`, `taskOutput`) and, since #445, tasks on persistent agents
  (`POST /api/instances/{id}/tasks`, with `output` and `logs` routes).
- **The capability catalog (#191):** core capabilities are Go plus
  chart templates; extensions are `AgentCapability` objects
  (`docs/design/capabilities.md`). `CapabilityInfo` already has
  `available` / `unavailableReason`.
- **Network:** instance namespaces have open egress. AgentHive's own pod
  gets an ingress NetworkPolicy only when `auth.networkPolicy.enabled`
  (proxy mode), and then agent pods **can't** reach it.
- **In-cluster HTTPS (#465)** is in (v0.6.8): AgentHive's Service has
  a TLS port 443, and every agent pod already gets the listener's CA at
  `/etc/agenthive/ca/ca.crt` with `AGENTHIVE_CA_FILE` pointing at it.
- **v0.7.0** removes the legacy capability fields from the
  `AgentInstance` CRD (#472, PR #620), so `capabilities` is the only
  shape, as this note assumes, and turns the agent volumes into
  standalone PVCs that can be resized (#548, PR #621). Resizing is a
  `PUT`, which an instance key can't call, and a child's volumes are
  deleted with it like any agent's ([decision 19](#decisions)).
- **Nothing** records which agent created another, limits how many an
  agent may create, or cleans up finished task agents.

## Decisions

| # | Question | Decision |
|---|---|---|
| 1 | Wait for per-user quotas (#187)? | **No** *(decided)*. Ship with per-parent limits; children count against the owner's quota once #187 lands. |
| 2 | What the key may do | **Children only** *(decided)*: a new key scope `instance`, see [below](#what-the-key-may-do-the-instance-scope). |
| 3 | Which credentials children may get | **Any credential available to the owner** *(decided)*, so a low-privilege orchestrator can create fully equipped workers. Narrowing comes with templates ([later](#lock-orchestrators-to-agent-templates-464)). |
| 4 | Core capability or extension | **Core** *(decided)*: almost all of it is server-side (key lifecycle, scope checks, lineage, cascade, limits, AgentHive's own NetworkPolicy), and admins must not be able to widen what the key grants by editing a definition. |
| 5 | Key expiry | **None** *(decided)*: valid while the capability is enabled and the agent exists; rotatable on demand. |
| 6 | Children when the parent is deleted | **Cascade** *(decided)*. |
| 7 | Recursion | **Depth 1** *(decided)*: an agent with a parent can never have `agenthive-access`. |
| 8 | Concurrent children per parent | **Configurable** *(decided)*: per agent, with a fleet default and a fleet maximum. |
| 9 | Finished child tasks | **Deleted 24 hours after they finish** *(decided)*, unless the orchestrator (or the owner) deleted them earlier. |
| 10 | Child modes | **Task and persistent** *(decided)*: a persistent worker plus #445 tasks fits a plan → implement → review loop on one worker. |
| 11 | A protected child when the parent is deleted | **The parent delete is refused** with a 409 naming the protected children *(decided)*. |
| 12 | Admin-owned orchestrators | The key sees what the owner sees **as a user** (own and shared resources, never other users'), but **may attach admin-only capabilities** to children when the owner is an admin *(decided)*. |
| 13 | Ownership transfer of a parent | **Children move with it** *(decided)*. |
| 14 | Instance keys only on an internal listener | **No** *(decided)*: one API port as today; a stolen key is handled by rotation and revocation. |
| 15 | `auth.mode: none` | The capability is **shown as unavailable**, with the reason *(decided)*. |
| 16 | Transport | **HTTPS only** *(decided)*: AgentHive gets an in-cluster TLS listener (#465); the capability never injects an `http://` URL. |
| 17 | Reading its own agent | **Allowed** *(2026-11-29)*: `GET /api/instances/{self}` only, read-only (no `details`, password, tasks or any other route on itself). The skill's "choose what to attach" starts from the parent's own spec. |
| 18 | Where the agent looks up the API | **Skill first, then the OpenAPI spec narrowed to the key's scope, then the built-in docs** *(2026-11-30)*. All three come from the AgentHive the agent runs in (`$AGENTHIVE_URL`), never the public docs site, so they match the running version. See [Where the agent looks things up](#where-the-agent-looks-things-up). |
| 19 | Volume retention for children | **Always `delete`** *(2026-12-04)*: a create with an instance key that asks for `volumeRetentionPolicy: "retain"` gets a 400. Children are deleted automatically (cascade, TTL), so retained ones would leave volumes nobody chose to keep. The owner can still switch a persistent child to `retain` through their own edit. |
| 20 | Saved configs for children | **Allowed** *(2026-12-04)*: a child may be created with `restoreConfigFrom` / `restoreConfigFromId`, and the key may list the owner's saved configs (`GET /api/saved-configs`, as a user). A saved config can hold a CLI sign-in, so it counts as a credential in the [security model](#security-model). |

## The capability

A core capability next to toolbox, browser, buildkit and terminal:

```go
// Describe() → CapabilityInfo
{
  ID: "agenthive-access", Tier: "core",
  DisplayName: "AgentHive access", Category: "Orchestration", HiveLabel: "AH",
  Summary: "Lets this agent create, run and delete its own child agents through the AgentHive API.",
  Compatibility: {AgentTypes: ["*"], Modes: ["persistent", "task"]},
  Requires: {Toolbox: true, AdminOnly: false},    // the skill uses curl, which only the toolbox has
  Settings: [
    {key: "maxChildren", type: "integer", default: <fleet default>, min: 1, max: <fleet maximum>,
     label: "Max concurrent children"},
  ],
  FleetSettings: [
    {key: "defaultMaxChildren", type: "integer", default: 3},
    {key: "maxChildrenLimit",   type: "integer", default: 10},
    {key: "finishedChildTTL",   type: "duration", default: "24h"},
    {key: "apiURL",             type: "string",  default: ""},   // empty: the in-cluster HTTPS URL (#465); must be https://
  ],
  Available: false, UnavailableReason: "requires authentication (auth.mode local, proxy or oidc)",  // under auth.mode none
}
```

On an instance it's one entry in the `capabilities` map:

```json
{ "capabilities": { "agenthive-access": { "maxChildren": 5 } } }
```

What it adds to the agent pod:

| Addition | Value |
|---|---|
| Secret `agenthive-access` in `hive-<id>` | `apiKey: ahk_…` (written once by AgentHive, never read back) |
| env `AGENTHIVE_URL` | `https://agenthive.<agenthive-ns>.svc`, AgentHive's in-cluster TLS listener (#465), or the `apiURL` fleet setting (must be `https://`). Never `http://` (decision 16). |
| env `AGENTHIVE_CA_FILE` | the CA certificate of that listener. Every agent already gets it from #465 (`/etc/agenthive/ca/ca.crt`); the capability adds nothing here |
| file `/etc/agenthive/access/api-key` | Secret volume mounted read-only |
| env `AGENTHIVE_INSTANCE_ID` | the agent's own ID, so the skill can say "your children are `?parent=$AGENTHIVE_INSTANCE_ID`" |
| skill `agenthive-access` | [below](#the-built-in-skill); text editable on the Harness page like other core skills |
| namespace label `agenthive.io/agenthive-access: "true"` | selects the namespace for AgentHive's own NetworkPolicy ([Network path](#network-path)) |

Validation (in `Validate`, so `POST /api/instances/check` catches it
before the dialog closes):

- refused under `auth.mode: none` (the catalog shows it as unavailable
  with the reason; decision 15);
- refused on any agent that has a `parentId`, whoever asks, the owner
  included (decision 7);
- `maxChildren` within `1..maxChildrenLimit`.

## The instance API key

Same format, hashing, store and authenticator as personal keys (#288),
with one new scope and one new annotation:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: ahk-3f9a…                     # by key ID, as today
  namespace: agenthive
  labels:
    agenthive.io/kind: api-key
    agenthive.io/owner-key: ok1c2d…   # as today, for listing by owner
    agenthive.io/instance: x7k2m9     # new: the agent the key belongs to
  annotations:
    agenthive.io/scope: instance      # new scope value
    agenthive.io/key-name: "agenthive-access: orchestrator"
    agenthive.io/created-at: "2026-12-02T10:00:00Z"
    agenthive.io/last-used-at: "…"
    # no expires-at: instance keys don't expire (decision 5)
data:
  hash: …
```

Lifecycle, all done by AgentHive while rendering the instance:

- **Issue:** when the capability becomes enabled (Create or Update), or
  when the agent-namespace Secret is missing. AgentHive generates the
  value, stores only its hash in its own namespace, and writes the value
  into the agent's `agenthive-access` Secret. It never reads that Secret
  back: if it's there, it's assumed current.
- **Revoke:** when the capability is disabled, when the agent is
  deleted, and when it re-issues (the old key Secret is deleted first).
  A startup sweep deletes instance keys whose instance no longer exists.
- **Rotate:** an explicit action (`POST /api/instances/{id}/agenthive-access/rotate`,
  owner or admin only, never the instance key itself): revoke, issue,
  restart the pod so the env picks up the new value.
- **Not a personal key:** instance keys don't count toward the 10-key
  limit, aren't listed by `GET /api/auth/keys`, and can't be deleted
  there. The agent's page shows the key's status instead
  ([UI](#ui)).

**Identity is resolved through the instance, not stored on the key.**
On each request the authenticator looks up the instance named by the
key's `agenthive.io/instance` label and acts as that instance's
**current** owner. So:

- a key whose instance is gone, or whose instance no longer has the
  capability enabled, is invalid immediately, even if revocation or the
  startup sweep hasn't run yet;
- an owner change (`PUT /api/instances/{id}/owner`) or an owner rekey
  after an auth-mode switch (`POST /api/owners/rekey`) carries over with
  no key changes.

The resulting `Identity` is `{Subject: <owner>, Via: "api-key",
APIKeyScope: "instance", Instance: "<id>"}`.

## What the key may do: the `instance` scope

`scope.go` today classifies every route as "allowed for `read-only`" or
not. The `instance` scope gets its own explicit allowlist (every route
must be classified, as now, so a new route is denied until someone
decides). On top of the route check, every `{id}` route checks that the
target's `parentId` is the key's instance; otherwise **404**, the same
answer as for an instance that doesn't exist, so the key can't probe for
other agents.

| Route | Instance key |
|---|---|
| `GET /api/auth/me` | yes (shows the owner, the scope and the instance) |
| `GET /api/instances` | yes, **filtered to the key's children** |
| `POST /api/instances`, `POST /api/instances/check` | yes: creates a **child** ([rules below](#creating-a-child)) |
| `GET /api/instances/{id}` | children, and **the key's own instance** (decision 17), so the skill can say "start from your own setup" |
| `DELETE /api/instances/{id}` | children only |
| `POST /api/instances/{id}/rerun` | children only |
| `GET`, `POST /api/instances/{id}/tasks`; `GET`, `DELETE …/tasks/{taskId}`; `GET …/tasks/{taskId}/output`, `…/logs` | children only |
| `GET /api/credentials`, `/api/repositories`, `/api/custom-skills` | yes: what the owner sees **as a user**, even if the owner is an admin (decision 12): their own and shared ones, names and metadata only (values never leave AgentHive anyway) |
| `GET /api/saved-configs` | yes: the owner's own saved configs **as a user**, even if the owner is an admin (decisions 12 and 20), so a child can be restored from one. Every other saved-config route is denied |
| `GET /api/capabilities`, `/api/capabilities/{id}`, `/api/settings/llm-endpoints`, `/api/agent-defaults`, `/api/runtime-classes`, `/api/settings/harness-tool-images` | yes (to build a valid create request) |
| `GET /api/openapi.json` (#432), `GET /docs/…` | yes (both are public routes anyway). With an instance key, `openapi.json` is **narrowed to the routes in this table** ([decision 18](#where-the-agent-looks-things-up)) |
| **everything else** | **no (403)**: `PUT` on instances, stop/start/restart, owner, deletion protection, `details`, `password`, every terminal, shell, browser and log WebSocket, workspace, every other saved-config route (delete, edit sessions), keys, owners, every `PUT /api/settings/…`, capability definitions |

### Creating a child

`POST /api/instances` with an instance key is an ordinary create on
behalf of the owner, subject to everything the owner is subject to (field
gating, admin-only capabilities, name rules, the precheck), plus:

- `parentId` is set by the server to the key's instance. A `parentId`
  in the request body is ignored (or 400; implementation detail).
- `capabilities` may not contain `agenthive-access` (decision 7).
- `deletionProtection` may not be set (only the owner protects a
  child; see [cleanup](#cleanup)).
- `mode` may be `task` or `persistent` (decision 10).
- Credentials, repositories and skills: any the owner may attach today
  as a user, by name or ID (decisions 3 and 12).
- `volumeRetentionPolicy` may not be `retain` (400, decision 19).
- `restoreConfigFrom` / `restoreConfigFromId`: any saved config the
  owner has as a user, under the same rules as the owner's own create
  (persistent mode, matching agent type) (decision 20).
- Admin-only capabilities: allowed when the owner is an admin
  (decision 12), refused otherwise, exactly as for the owner.
- The child limit is checked, in the precheck and again under the
  create lock ([limits](#limits)).

The child's **owner is the parent's owner**. To the owner, a child is an
ordinary agent of theirs: they see it in the table (grouped under the
parent), can open its terminal, edit it, protect it or delete it.

## Children: lineage, limits, cleanup

### Lineage

- `StoredSpec.ParentID` / CR `spec.parentId`: set once at create,
  immutable, never settable through the API.
- Label `agenthive.io/parent: <parent id>` on the child's CR and
  namespace, so "children of X" is a label selector, not a scan.
- API: `parentId` on instance responses; `GET /api/instances?parent=<id>`;
  `childCount` on the parent's list entry.
- **Ownership transfer** of a parent (`PUT /api/instances/{id}/owner`)
  moves its children to the new owner in the same operation (decision
  13). Transferring a child on its own is refused while it has a
  parent, so a parent and its children always share one owner. The
  parent's key follows automatically, since it resolves the owner
  through the instance.

### Limits

- **`maxChildren` per parent** (decision 8): per-instance setting,
  default `defaultMaxChildren` (3), at most `maxChildrenLimit` (10);
  both fleet settings on the Harness page.
- **What counts:** every existing child that isn't a finished task, i.e.
  persistent children (running or stopped, they hold volumes) and task
  children whose `taskStatus` is `Running`. Finished task children don't
  count while they wait for cleanup.
- **Enforcement:** in `CheckCreateAvailable` (fast, knowable failure:
  `409 "3 of 3 children in use"`), and again inside create under a
  per-parent lock, so two concurrent creates can't both pass. AgentHive
  runs one replica, so an in-process lock is enough, the same as the
  name-claim guarantee.
- **Per owner:** #187's quotas, once they exist, apply to children like
  any other agent and are the hard ceiling.

### Cleanup

- **Parent deleted → children deleted** (decision 6), task and
  persistent alike, through the normal delete path (namespaces,
  capability namespaces, volumes per their retention policy). The delete
  dialog lists the children (from `?parent=`). If a
  child has **deletion protection** (only the owner can set it), the
  parent delete is refused with a 409 naming the protected children
  (decision 11); the owner unprotects or deletes them first. The
  delete dialog says so before the owner confirms.
- **Capability disabled on the parent:** the key is revoked; children
  stay, still linked, still deleted with the parent. Re-enabling issues
  a new key that manages the same children (scope is by `parentId`, not
  by key).
- **Finished child tasks** (decision 9): a task-mode child whose
  `taskStatus` is `Succeeded` or `Failed` is deleted `finishedChildTTL`
  (24h) after `taskCompletedAt`, by the controller, unless it has
  deletion protection (the owner's way of keeping one). Persistent
  children aren't deleted by the TTL, nor are the task records on them.
- Agents created by humans or personal keys have no `parentId` and are
  never touched by any of this.

## Network path

- **HTTPS only** (decision 16). Agents call `AGENTHIVE_URL`, by default
  AgentHive's in-cluster **TLS listener**
  (`https://agenthive.<ns>.svc`, Service port 443 → container port 8443,
  designed in #465), and trust it through `AGENTHIVE_CA_FILE`. Instance
  egress is open, so this works with no change when AgentHive's pod has
  no NetworkPolicy.
- The `apiURL` fleet setting may override the URL (an internal ingress,
  or the public URL in `auth.mode: local`) but must be `https://`. If
  the TLS listener is off and `apiURL` is unset, the capability is
  unavailable with the reason. The public URL isn't the default: in
  `auth.mode: proxy` it's behind the auth proxy, which rejects `ahk_`
  bearer tokens.
- When `auth.networkPolicy.enabled` is on, the chart adds a second peer
  to AgentHive's policy: namespaces labelled
  `agenthive.io/agenthive-access: "true"`, which AgentHive sets only on
  agents that have the capability, on port 8443. Other agent namespaces
  stay unable to reach AgentHive.

## The built-in skill

Generic, short, and safe to read for any agent type. Outline:

- **What you have:** `AGENTHIVE_URL`, your own ID, and the instance key
  in `/etc/agenthive/access/api-key` (read automatically by `ah`)
  `AGENTHIVE_INSTANCE_ID`, and your scope: only agents you create; up to
  N at a time; finished task agents are deleted after 24h; your children
  are deleted with you.
- **Copy-paste `curl` for:** listing what you can attach (credentials,
  repositories, skills, LLM endpoints); creating a task agent
  (`mode: "task"`, `taskInstructions`, credentials by name, repos);
  the precheck; polling `GET /api/instances/{id}` for `phase` and
  `taskStatus`; reading `taskOutput`; for persistent children, running
  a task with `POST /api/instances/{id}/tasks` and reading
  `…/tasks/{taskId}/output`; deleting with `?confirm=true`.
- **Choosing what to attach:** start from your own spec
  (`GET /api/instances/$AGENTHIVE_INSTANCE_ID`), then a short "the child
  needs to… → attach" table (LLM, code, GitHub, images, web UI,
  throwaway Kubernetes, another cluster, toolbox) and pointers into
  `GET /api/capabilities`. A persistent child can start from one of
  the owner's saved configs (`GET /api/saved-configs`,
  `restoreConfigFromId`), for example one that's already signed in to
  its CLI. The gotcha that a `capabilities` map turns off
  everything it doesn't list (the toolbox and the terminal included).
  Which capabilities *a project's* workers need can be captured in an
  Agent Template and allowlisted on the orchestrator (#464).
- **Rules:** task instructions are prompts for an LLM agent, not shell
  commands; a child has nothing you don't attach (it needs its own LLM
  credential and repo credentials); never put secret values in
  instructions (attach a credential instead); delete children when done;
  a 409 on create means you're at your limit, so wait for or delete one.
- Points to the `k8s-awareness` skill for the in-pod `KUBECONFIG`
  caveat only if that capability is also attached.
- **Where to look further:** the three places below, in that order, and
  the line "the docs describe the whole API; your key can only do what
  this skill lists; a 403 means not allowed, not a bug, so don't work
  around it (no personal keys, no terminals)".

### Where the agent looks things up

Decision 18. The skill can't show every field, and a field the skill
doesn't show (say `cloneIntoSubdir`) would otherwise be a guess. The
agent looks things up in three places, in this order:

| # | Where | What it answers | Notes |
|---|---|---|---|
| 1 | The built-in skill | the common operations, as copy-paste `curl`, and the rules | short; the normal path never needs more |
| 2 | `GET $AGENTHIVE_URL/api/openapi.json` with the instance key (#432) | the exact routes, fields and errors | **narrowed to what the key may call**: with an instance key the response holds only the routes in the [instance scope table](#what-the-key-may-do-the-instance-scope), about 20 of 129. The rest would only answer 403, cost tokens and tempt the agent to try them. Without a key the route returns the full spec, as #432 defines it, so the skill says to send the key |
| 3 | `GET $AGENTHIVE_URL/docs/llms.txt` and the `.md` pages it lists (#489) | how things work and why: conventions (strict decoding, the error shape, `?confirm=true`), the task lifecycle, the API guides (#433) | the built-in docs as Markdown, not the HTML site or the interactive reference, which a `curl` agent can't use |

Why these sources are safe to point an agent at:

- **Same version.** The spec and the docs are built into the image the
  agent talks to. The public site (#195) follows the latest release, so
  the skill never points there.
- **Not editable at runtime.** Unlike the skill text (editable on the
  Harness page) or custom skills, the spec and the docs come only from
  the repo, so they're not a way to inject instructions into the agent.
- **No extra access.** `/docs/…` and `/api/openapi.json` are public
  routes; reading them grants nothing. The narrowing is about relevance,
  not secrecy.
- **Same network path.** Both are served by AgentHive itself, so they're
  on the in-cluster TLS listener (#465) with no NetworkPolicy change.

Narrowing: the spec handler filters `paths` to the operations that the
caller's scope allowlist permits (the same allowlist the authenticator
enforces, so they can't disagree), and drops components no remaining
operation references. A test checks that every operation in the
narrowed spec is in the `instance` allowlist and the other way round.
A drift test also checks that every route and request field in the
built-in skill's `curl` examples exists in the narrowed spec.

## Audit

- Audit records for instance keys add `actor.instance: <parent id>` next
  to the existing `via: api-key` and `authKeyId`.
- Child create and delete are audited like any create/delete, with the
  child as target and `parentId` in the record.
- Deletes AgentHive does on its own (cascade, the TTL) are audited with
  actor `system:cascade` / `system:child-ttl` and the child and parent
  IDs.
- Key issue, revoke and rotate are audited (key ID only, never the
  value).

## UI

- **Dialog, Capabilities step:** an "AgentHive access" card; its
  setting is "Max concurrent children". Hidden for agents that have a
  parent; shown as unavailable under `auth.mode: none`.
- **Agent page:** key status "Issued 2 Dec, last used 5 min ago" with
  **Rotate key** (never the value); "Children: 2 of 3" with links.
- **Agents table:** children grouped under their parent (expandable
  row; a "created by <parent>" marker that ties into #177's task
  marker).
- **Hive view:** children drawn next to their parent, linked.
- **Delete dialog** of a parent: "Also deletes 2 children: …".
- **Harness page:** the capability's fleet settings and skill text.

## Security model

What an instance key **can't** do: see or touch any agent that isn't
its child (404); read any credential value through the API; open a
terminal, shell or browser of any agent, children included; change
settings, capability definitions, keys or owners; create a child with
`agenthive-access`; exceed `maxChildren`.

What it **can** do, and what that means:

- **It can reach every credential the owner has, indirectly.** It can
  create a child with any of the owner's credentials attached and
  instruct it to print one, then read the child's output. This is
  accepted *(decided, decision 3)*: the orchestrator is narrow in what
  it holds, not in what it can reach. Prompt injection into an
  orchestrator (from a repo, an issue, a web page) is therefore about as
  serious as prompt injection into an agent that holds all those
  credentials. The same goes for the owner's **saved configs**
  (decision 20): one can hold a CLI sign-in, and a child restored from
  it has that sign-in. The [template lock](#lock-orchestrators-to-agent-templates-464)
  narrows this reach to the templates selected by the owner.
- **It can spend compute:** up to `maxChildren` agents at a time, each
  with whatever resources the owner may request, and with no owner-wide
  ceiling until #187.
- **A stolen key** (anyone who can read the agent's env, e.g. root in
  the pod) keeps working until the capability is disabled, the key is
  rotated or the agent is deleted, since it has no expiry. It works
  from anywhere that can reach AgentHive's API, including its public
  URL: instance keys aren't bound to an internal listener (decision
  14). `last-used-at` on the agent page and the audit log's
  `actor.instance` are how an owner or admin spots misuse; **Rotate
  key** or disabling the capability ends it.
- **Admin owners:** the key never gets an admin's cross-user reach (it
  sees the owner's own and shared resources only), but it may attach
  admin-only capabilities to children (decision 12). So an admin's
  orchestrator can create, for example, k8s-sandbox children; admins
  should give it only to agents they'd trust with that.

`docs/reference/security.md` gets a section "Agents that create agents"
with this list, and `docs/concepts/security-model.md` a line in its
overview.

## Lock orchestrators to Agent Templates (#464)

An orchestrator can now be limited to selected Agent Templates:
an orchestrator may create children **only from Agent Templates**
(#105), not from free-form create requests.

```json
{ "capabilities": { "agenthive-access": {
    "maxChildren": 5,
    "children": { "source": "templates", "templates": ["<template-id>", "<template-id>"] }
} } }
```

- `source: any` is the default and preserves unrestricted create behavior;
  `templates` requires at least one template ID.
- With `templates`, the instance key accepts only `{name, template|templateId,
  parameters}` for a listed template. A template name resolves as usual before
  the allowlist check. A normal create body and an unlisted visible template
  return 403; templates outside the key's read allowlist return 404.
- The key can list only allowed templates. Credential, repository, custom
  skill, and saved-config listings return 403 because the template fixes those
  references. Template IDs are validated for the orchestrator owner when saved
  and again at deployment.
- A template cannot be deleted while an orchestrator allowlist names it.
  The API reports visible orchestrators in `usedBy` and returns 409 on delete,
  counting any hidden orchestrators without revealing their names.


## Phasing

1. **Key and scope** (#459): the `instance` scope, the authenticator's
   resolution through the instance, issue/revoke/rotate, the startup
   sweep, the route allowlist and the children-only check; the
   scope-narrowed `GET /api/openapi.json` (needs #432 serving it).
2. **Capability and lineage** (#460, needs #465 for the HTTPS URL): the core capability (Describe, settings,
   Secret, env, skill, namespace label), `parentId`, the label, the
   list filter, depth 1, `maxChildren` with the precheck, the chart's
   NetworkPolicy peer; the skill's "where to look further" section and
   its drift test (needs #489 for the Markdown docs, #433 for the API
   guides).
3. **Cleanup** (#461): cascade on parent delete, the finished-task TTL, audit.
4. **UI** (#462): the dialog card, key status and rotate, children on the agent
   page, grouping in the table and Hive, the parent's delete dialog.
5. **Docs** (#463): `api/openapi/openapi.yaml` and the API guides
   (`docs/api/guides/`), `docs/reference/security.md` and
   `docs/concepts/security-model.md`, the `docs/use/` pages (create and
   edit, agent page, agents list), `docs/admin/harness-page.md`,
   `docs/admin/network.md`, `docs/architecture.md`,
   `docs/reference/glossary.md`, README; check that `docs/index.md`
   matches what shipped. Where each goes: `docs/AGENTS.md`.
6. **Template lock** (#464): allowlisted template deployment and scoped template reads.

Phases 1 and 2 touch RBAC-adjacent auth and namespace handling, so their
PRs run the release-testing create rows and `upgrade-rerender`, plus a
new row `agenthive-access-child-lifecycle`.

## Acceptance

On k8s-03, with `auth.mode: local` and two users:

- an agent with `agenthive-access` creates a task child with its key,
  follows it to completion, reads its output and deletes it; it also
  creates a persistent child, runs a task on it and reads that output;
- a child create with `volumeRetentionPolicy: retain` gets a 400; a
  persistent child restored from one of the owner's saved configs comes
  up with that config (signed in), and the key lists only the owner's
  own saved configs;
- with its key, `GET /api/openapi.json` returns only the instance-scope
  routes; from the pod, `$AGENTHIVE_URL/docs/llms.txt` and a page it
  lists return Markdown;
- the key gets 404 on the other user's agents and on the owner's own
  non-children, 403 on terminals, settings and `PUT`, and 409 past
  `maxChildren`; creating a child with `agenthive-access` is refused;
- the key stops working at once when the capability is disabled, the
  key is rotated, or the agent is deleted;
- deleting the parent deletes its children; with one child protected,
  the parent delete is refused with a 409 naming it; a finished task
  child left alone is gone after the TTL (tested with a short TTL);
- transferring the parent to another user moves its children too, and
  the key keeps working as the new owner;
- an admin-owned orchestrator can attach an admin-only capability to a
  child but doesn't see other users' credentials; a user-owned one gets
  the usual refusal;
- under `auth.mode: none` the capability is listed as unavailable with
  the reason, and a create that asks for it is refused;
- children show under their parent in the table, the agent page and the
  Hive view;
- with `auth.networkPolicy.enabled`, the parent reaches AgentHive and an
  agent without the capability doesn't.

## Open questions

None at the moment. Settled in the 2026-11-29 session: child modes
(decision 10), protected children on parent delete (11), admin-owned
orchestrators (12), ownership transfer (13), no internal listener (14)
and `auth.mode: none` (15). Settled on 2026-12-04: volume retention
(19) and saved configs (20) for children.

## Alternatives considered

- **Key with the owner's full rights** (scope `full`). Simplest, but a
  prompt-injected agent could delete, edit or open terminals on every
  agent the owner has. Rejected (decision 2).
- **An extension with a generic "AgentHive key" secret kind.** Keeps
  the pod side as data, but the scope checks, lineage, cascade and
  NetworkPolicy are Go regardless, and an editable definition could
  widen what the key grants. Rejected (decision 4).
- **Children limited to the parent's own credentials.** Rules out the
  low-privilege orchestrator pattern. Rejected for now (decision 3);
  templates narrow it instead.
- **Keys with expiry and automatic rotation.** Rotation needs a pod
  restart to refresh the env, which would interrupt a running
  orchestrator. Rejected (decision 5); manual rotation instead.
- **Instance keys accepted only on an internal listener** (a second
  Service port the public ingress doesn't route), so a stolen key
  couldn't be used from outside the cluster. Rejected (decision 14):
  one API port as today; rotation, revocation and audit cover misuse.
- **Detaching protected children on parent delete** (clear `parentId`,
  delete the rest). Rejected (decision 11): a silent detach is
  surprising; the owner decides explicitly.
- **The full, unfiltered OpenAPI spec as the agent's reference.**
  Simpler, but about 110 of its routes answer 403 to an instance key:
  wasted tokens, and an invitation to try them. Rejected (decision 18);
  narrowed per scope instead.
- **An MCP server** exposing the child operations as typed tools
  (`create_child`, `run_task`, …). opencode, Claude Code and Codex all
  speak MCP, the tools would describe themselves, and the toolbox
  (`curl`) would no longer be required. But it's a second protocol to
  secure and keep in step with the REST API, plus per-harness config
  wiring. Not now (decision 18); worth a look once the REST surface is
  stable.
- **Kubernetes RBAC for agents** (a ServiceAccount allowed to create
  `AgentInstance` CRs). Bypasses AgentHive's ownership, validation,
  limits and audit. Rejected.
