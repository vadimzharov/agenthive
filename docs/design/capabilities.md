# Design note: the capability catalog

Status: **approved** by the maintainer on 2026-11-24 (tracking issue
#191; also sets the format that user-defined capabilities, #192, will
use). Decisions were taken with the maintainer in design sessions on
2026-11-23 and 2026-11-24. Implementation is split into the sub-issues
listed under [Phasing](#phasing).

User-defined capabilities have their own note,
[Custom capabilities](custom-capabilities.md) (#192). Where the two differ,
that note is right.

**Conclusion:** capabilities become a catalog with two tiers behind one
API. **Core** capabilities (toolbox, browser, buildkit, terminal) stay in
Go and hand-written chart templates. **Extensions** (registry,
code-server, k8s-awareness, k8s-sandbox, and every future or user-defined
capability) are data: `AgentCapability` objects that admins add or change
with `kubectl apply` or the Harness page, **without a code change or a
release**. An extension can bring its own Helm chart, installed into a
namespace of its own (`hive-<id>-<shortName>`), plus a skill, env vars,
credentials and, optionally, init containers and sidecars in the agent
pod. The agent's base chart knows nothing about extensions: AgentHive
adds what each one asks for to the rendered agent manifests, as typed
additions, before Helm applies them. Instances name
their capabilities in a `capabilities` map. The REST API accepts and returns
only this map; the CRD retains old flat properties temporarily as
schema-only storage compatibility for skipped-release upgrades.

Diagrams of this design are in [`191/README.md`](191/README.md#architecture-diagrams)
(`191/architecture.html`, also saved as PNGs).

## Contents

- [Goals](#goals)
- [Where things stand today](#where-things-stand-today)
- [Decisions](#decisions)
- [Two tiers, one catalog](#two-tiers-one-catalog)
- [The catalog API](#the-catalog-api)
- [The extension format: `AgentCapability`](#the-extension-format-agentcapability)
- [Today's extensions as definitions](#todays-extensions-as-definitions)
- [Core capabilities](#core-capabilities)
- [Instances: the `capabilities` map](#instances-the-capabilities-map)
- [Settings schema](#settings-schema)
- [Rendering and lifecycle](#rendering-and-lifecycle)
- [Where definitions live](#where-definitions-live)
- [Security model](#security-model)
- [UI](#ui)
- [Migration](#migration)
- [Phasing](#phasing)
- [Open questions](#open-questions)
- [Alternatives considered](#alternatives-considered)

## Goals

1. **Add or change a capability without a code change.** A new
   capability that only uses existing building blocks needs no Go, no
   chart change and no release. Code changes only when a new *kind* of
   building block is needed, which should be rare.
2. **Users (admins) can add their own capabilities**, typically an
   existing Helm chart plus a skill that teaches the agent to use it.
3. **One catalog** for the Create/Edit dialog (#245), the Harness page and
   API clients, whatever tier a capability is in.
4. **Keep the agent's own release safe.** An extension can't break the
   agent's Helm release, and a capability never changes running agents
   silently (#292).

Non-goals: changing how core capabilities work internally (buildkit is
being rewritten in #296 independently); a marketplace or capability
sharing between installs (export/import is a later step, see #192).

## Where things stand today

- **One chart, one release per instance.** `charts/agenthive-instance` is
  embedded in the AgentHive binary and installed in-process with the Helm
  SDK (`internal/helmutil`), one release per instance namespace
  (`hive-<id>`). There are no subcharts and no per-capability charts.
- **Every core capability is hand-coded in three places:** a Go type in
  `internal/instances/capabilities.go` (`Enabled`, `Validate`,
  `ApplyValues`, `RequiresToolbox`, `SkillProvider`); a values block in
  `values.yaml` (`browser:`, `codeServer:`, `buildkit:`,
  `opencodeTerminal:`, `skills.<name>`); and templates, either in their own
  files (`buildkitd-deployment.yaml`, a
  Service/Ingress/HTTPRoute/Secret per web surface) or inline in
  `statefulset.yaml` (961 lines) and `task-job.yaml` (601 lines). Env vars
  such as `BUILDKIT_HOST` and the CDP URL are
  repeated once per agent type's container.
- **Some of it isn't Helm at all.** The k8s sandbox (namespace, RBAC,
  quota, NetworkPolicies) and the namespace PSA level are created by Go
  (`ensureK8sSandbox`, `namespace.go`).
- **buildkit already has a namespace of its own** (#296): `hive-<id>-build`
  (PSA privileged, mTLS, its own NetworkPolicy), rendered by the agent's
  release with an explicit `namespace:` on its objects.
- **The agent's main container has one name:** `agent` for every agent type
  and mode. `shell.go` (terminal), task logs and `configsave.go` (Save config)
  use that stable name.
- **Fleet-wide settings** are stored per capability and exposed through
  `/api/capabilities/{id}/fleet-settings`; buildkit isolation has a narrow
  user-readable projection at `/api/capabilities/buildkit/isolation`.
- **Legacy CR storage fields** remain in the `AgentInstance` CRD schema for
  compatibility while the startup migration backfills maps. REST structs
  expose only `capabilities`. The retained schema fields are:
  `codeServerEnabled`, `codeServerHost`, `codeServerPassword`,
  `browserEnabled`, `browserHost`, `browserPassword`,
  `opencodeTerminalEnabled`, `opencodeTerminalHost`, `buildkitEnabled`,
  `registryEnabled`, `k8sSandboxEnabled`, `k8sSandboxNamespace`,
  `k8sAwarenessEnabled`, `toolboxEnabled`, `toolsDeliveryMode`,
  `dockerConfigCredentialIds`. The request decoder rejects these names and
  role gating now reports map paths (`gating.go`).

So every new capability means new fields in five places, new template
code, a new Harness card and a new dialog section, and users can't add
one at all.

## Decisions

| Question | Decision |
|---|---|
| Tiers | **Core** (toolbox, browser, buildkit, terminal): Go + chart templates. **Extensions** (registry, code-server, k8s-awareness, k8s-sandbox, all future and user-defined): data. Both appear in one catalog. The agent runtime image is the base of every pod, not a capability. |
| Extension definitions | `AgentCapability` objects (a CRD) in AgentHive's own namespace, the source of truth. Built-in extensions ship as YAML embedded in the binary that only **seeds** them. |
| What an extension can contain | An optional Helm chart in its own namespace `hive-<id>-<shortName>`, a skill, agent env vars and credential references, optional init containers and sidecars in the agent pod, optional files and objects in the agent namespace, optional web surfaces, optional agent rights inside its own namespace. |
| How extensions reach the agent pod | **Typed additions applied by a Helm post-renderer** (decided 2026-11-24). The base chart renders the agent as it does without extensions and has no extension slots. AgentHive's post-renderer finds the agent workload and adds each extension's env vars, init containers, sidecars, volumes, files and objects, then Helm applies the result as one release. Only typed additions, never free-form JSON or strategic-merge patches. See [How additions are applied](#how-additions-are-applied). |
| The agent's main container | Called **`agent`** in every workload, for every agent type and mode. opencode's `opencode` and the task Job's `task` are renamed. No backward compatibility is kept for the old names. |
| Installing extension charts | With AgentHive's own service account, after validating the rendered manifests. Saving a definition with a chart shows a warning that the admin is responsible for what the chart does. (Impersonation considered, not chosen, see [Alternatives](#alternatives-considered).) |
| Who adds capabilities | Admins only. Owners pick from the catalog. |
| When user-defined capabilities arrive | **Later, in #192.** #191 ships the format, the CRD and the four built-in extensions; it doesn't let anyone add a new definition. **New capability**, admin-supplied OCI charts and the responsibility warning come with #192, in steps: see [Custom capabilities](custom-capabilities.md). |
| Where charts come from | Always an **OCI URL** (`oci://…`), pinned to a version. No HTTP chart repos and no uploads. Air-gapped installs mirror the chart into an OCI registry they can reach. Built-in extensions use charts embedded in the binary (`builtin://`). |
| What charts may create | Namespaced workloads and services in their own namespace only. **No DaemonSets and no Ingress/HTTPRoute**: web UIs go through AgentHive's surfaces. **No Role, RoleBinding or NetworkPolicy** (decided 2027-01-02 for #192): the definition declares access instead. |
| AgentHive upgrade vs. an edited built-in extension | Unedited ones update automatically; edited ones keep the admin's version and Harness offers the newer built-in with a diff and **Reset to built-in**. |
| Instance API | A `capabilities` map keyed by capability id is the source of truth. Flat request/response fields are removed in v0.6.5. The CRD keeps schema-only flat properties for storage compatibility until a later release can safely remove them after all writers and records are migrated. |
| Settings UI | Generated from a small settings schema; a capability may name a custom frontend component as an escape hatch. |
| Toolbox | A core catalog entry, added by default, removable. Owners choose its **image** from a list that shows each image's name, description and image reference, like the capability picker. The Harness toolbox image list gets a **description** (today's `comment` field, renamed and shown to owners). |
| Cluster-wide backends | A `backend` section is reserved in the format and built with the first capability that needs it (Telegram #189 or shared memory #249). |
| buildkit | Stays core. Left alone until #296 merges. |

## Two tiers, one catalog

| | **Core** | **Extension** |
|---|---|---|
| Members | toolbox, browser, buildkit, terminal (ttyd) | registry, code-server, k8s-awareness, k8s-sandbox, every future or user-defined one |
| Defined in | Go (`capabilities.go`) + hand-written chart templates | `AgentCapability` objects |
| Changing one | Code change + release | `kubectl apply` or Harness, no release |
| Can do | Anything the code does: extra namespaces, mTLS, privileged isolation, kubelet feature checks | A fixed set of building blocks (below), within the [security limits](#security-model) |
| Admins can edit | Fleet-wide settings only (images, resources, isolation mode, Hive label) | The whole definition |

**Shared by both tiers:** the catalog API, the settings schema, the
instance's `capabilities` map, Hive hexes, role gating, the Create/Edit
dialog and the Update detection (#292). The UI and API clients can't tell
the tiers apart.

## The catalog API

`GET /api/capabilities` returns every capability, core and extension, in
catalog order. Example entries (shortened):

```json
[
  {
    "id": "browser",
    "tier": "core",
    "source": "builtin",
    "displayName": "Browser (Chromium)",
    "category": "Dev tools",
    "hiveLabel": "WEB",
    "summary": "A Chromium the agent drives over CDP: open pages, read console errors, take screenshots.",
    "description": "…markdown…",
    "requires": { "toolbox": true, "envCredentialKeys": [], "adminOnly": false, "kubernetesVersion": null },
    "compatibility": { "agentTypes": ["*"], "modes": ["persistent", "task"], "builtInFor": [] },
    "adds": { "sidecars": ["browser"], "namespaces": [], "podSecurity": "baseline", "surfaces": ["web"] },
    "skill": { "name": "browser" },
    "settings": [
      { "key": "web", "type": "surface", "label": "Web UI", "password": true }
    ],
    "fleetSettings": [
      { "key": "image", "type": "image" },
      { "key": "resources", "type": "resources" }
    ],
    "available": true,
    "unavailableReason": null
  },
  {
    "id": "postgres",
    "tier": "extension",
    "source": "custom",
    "displayName": "PostgreSQL",
    "category": "Data",
    "hiveLabel": "PG",
    "summary": "A Postgres database for this agent, in its own namespace.",
    "requires": { "toolbox": false, "envCredentialKeys": [], "adminOnly": false },
    "compatibility": { "agentTypes": ["*"], "modes": ["persistent"] },
    "adds": { "sidecars": [], "namespaces": ["hive-<id>-pg"], "podSecurity": "restricted", "surfaces": [], "chart": "oci://registry.example.com/charts/postgresql:16.4.1" },
    "skill": { "name": "postgres" },
    "settings": [ { "key": "storage", "type": "quantity", "default": "5Gi" } ],
    "available": true
  }
]
```

- `available`/`unavailableReason` are computed **for the caller** (role
  gating, #228). Compatibility with the agent type and mode is evaluated
  by the client from `compatibility`, and validated again by the server.
- `GET /api/capabilities/{id}` adds the full description and the skill's
  `SKILL.md` (what the dialog's **View** shows).
- `GET/PUT /api/capabilities/{id}/fleet-settings` replaces the
  former per-concern settings routes; the old routes return `404`.
- Admin-only: `POST/PUT/DELETE /api/capabilities/{id}` for extension
  definitions (the same objects `kubectl` sees), and
  `POST /api/capabilities/{id}/validate` for a dry run.

## The extension format: `AgentCapability`

A namespaced CRD in AgentHive's namespace, so two AgentHive installs on
one cluster don't collide. Every block except the metadata is optional.

```yaml
apiVersion: agenthive.io/v1alpha1
kind: AgentCapability
metadata:
  name: postgres                 # the capability id, used in instance specs
  namespace: agenthive
spec:
  # --- catalog metadata
  displayName: PostgreSQL
  shortName: pg                  # namespace suffix: hive-<id>-pg (DNS label, ≤ 20 chars,
                                 # unique; "build" is reserved for core buildkit)
  category: Data
  hiveLabel: PG
  summary: A Postgres database for this agent, in its own namespace.
  description: |
    …markdown shown by View…
  compatibility:
    agentTypes: ["*"]            # or [opencode, claude, codex]
    modes: [persistent]          # persistent, task
  requires:
    toolbox: false
    tools: [curl]               # commands that must be in the toolbox
    envCredentialKeys: []       # env credential keys the agent must provide
    adminOnly: false             # true: only admins can attach it (#228)

  # --- settings (see "Settings schema")
  settings:                      # per instance, set in the Create/Edit dialog
    - { key: storage, type: quantity, default: 5Gi, label: Storage }
    - { key: ide, type: surface, label: IDE web UI, defaultExternal: true }
  fleetSettings:                 # fleet-wide, set on the Harness page
    - { key: image, type: image, default: "docker.io/library/postgres:17" }

  # --- secrets AgentHive generates per instance and hands to both sides
  secrets:
    - name: password             # random 32 chars, kept in the instance's Secret
      length: 32

  # --- the capability's own namespace and chart
  namespace:
    podSecurity: restricted      # restricted | baseline (never privileged)
    quota: { cpu: "2", memory: 4Gi, storage: 20Gi, pods: "10" }   # optional; unset = Harness default
    deletePolicy: delete         # delete | retain (with the agent's volume retention)
  chart:
    oci: oci://registry.example.com/charts/postgresql   # the only source for user charts
    version: 16.4.1              # pinned; changing it marks agents "behind"
    digest: sha256:…             # optional, verified on pull
    credentialRef: null          # optional: a saved registry credential for a private OCI registry
    values: |
      auth:
        username: agent
        password: "{{ .secrets.password }}"
        database: app
      primary:
        persistence: { size: "{{ .settings.storage }}" }
    readiness: { timeout: 5m }   # agent starts only after the release is ready

  # --- what reaches the agent
  agent:
    env:
      - name: DATABASE_URL
        value: "postgres://agent:{{ .secrets.password }}@pg-postgresql.{{ .namespace }}.svc:5432/app"
    envFromCredential: []        # never implemented; #192 replaces it with a field on sidecars
    access:                      # NetworkPolicy into this namespace, these ports only
      - port: 5432
        from: [agent]            # default; may also name core capabilities (buildkit)
                                 # or other extensions of this agent (k8s-sandbox)
    role: null                   # rules for an agent Role inside this namespace only (see k8s-sandbox)
    serviceAccountToken: false   # true: mount the agent SA token (needed with role)
    initContainers:              # run before the agent, after the chart's own init containers
      - name: wait-for-db
        image: "{{ .fleet.image }}"
        command: ["sh", "-c", "until pg_isready -h pg-postgresql.{{ .namespace }}.svc; do sleep 2; done"]
    sidecars: []                 # containers in the agent pod (see code-server)
    volumes: []                  # volumes for the init containers and sidecars
    files: []                    # files in the agent container, e.g.
                                 #   [{ path: /etc/pg/ca.crt, content: "…" }]  → ConfigMap + mount
                                 #   [{ path: /etc/pg/pass, secret: password }] → Secret + mount
    podSecurity: restricted      # what the init containers and sidecars need: restricted | baseline
    surfaces: []                 # web UIs exposed through AgentHive's routing (see code-server)

  # --- the skill
  skill:
    name: postgres
    content: |
      ---
      name: postgres
      description: A Postgres database for this agent -- use it for tests and migrations.
      ---
      Connect with `$DATABASE_URL` (psql is in the toolbox). The data lives
      until the agent is deleted. Don't store anything you can't lose.

  # --- reserved, not implemented in #191
  backend: null                  # one shared Deployment per cluster (Telegram #189, shared memory #249)
```

`defaultExternal` is an optional setting field for `surface` settings. When
true, adding that capability preselects its external URL if a default domain
is configured. Omitted or false keeps the surface unchecked. It has no effect
on non-surface settings; definitions that set it on another type are invalid.
The built-in code-server IDE opts in, while Web share stays off.

### Templating

Strings in `chart.values`, `agent.env`, `agent.initContainers`,
`agent.sidecars`, `agent.files` and `skill` are Go templates with a fixed context and a small function set (`quote`,
`default`, `b64enc`, `toYaml`, `trunc`, `lower`, `upper`; no `lookup`,
no `env`, no file access):

| Name | Value |
|---|---|
| `.instance.id`, `.instance.name`, `.instance.agentType`, `.instance.mode` | the agent |
| `.release` | the agent's release name (`hive-<id>`) |
| `.agentNamespace` | `hive-<id>` |
| `.namespace` | this capability's namespace (`hive-<id>-<shortName>`) |
| `.settings.<key>` | per-instance settings, defaults applied |
| `.fleet.<key>` | fleet-wide settings |
| `.secrets.<name>` | generated secrets |
| `.surfaces.<key>.host`, `.surfaces.<key>.url` | resolved surface hosts |
| `.surfaces.<key>.password` | the surface's password (only usable in sidecar `env`, rendered as a `secretKeyRef`) |

Init container and sidecar `env` entries that reference `.secrets` are
rendered into a Secret and wired with `secretKeyRef`, never into the pod
spec as plain values. The same goes for agent `env` entries that
reference `.secrets` (as with `DATABASE_URL` above).

### Building blocks and where they render

Everything under `agent` is a **typed addition**: the post-renderer
applies it to the rendered agent workload (see [How additions are
applied](#how-additions-are-applied)). Each type is written once in Go
and works the same for every agent type and for both the StatefulSet
and the task Job.

| Block | Renders into | Generic code needed (once) |
|---|---|---|
| `namespace` + `chart` | A namespace `hive-<id>-<shortName>` and a Helm release of the same name in it | namespace setup (PSA, quota, LimitRange, default-deny NetworkPolicy, ownership check), chart pull, manifest validation, install/upgrade/uninstall |
| `secrets` | The instance Secret + chart values + agent Secret | generation and storage |
| `agent.env`, `agent.envFromCredential` | Env on the `agent` container; values from secrets go through an extension Secret + `secretKeyRef` | addition: env |
| `agent.initContainers` | Init containers on the agent pod, after the chart's own (toolchain copy, `ssh-stage`) | addition: init container |
| `agent.sidecars` | Containers on the agent pod, after `agent` and the core sidecars | addition: sidecar |
| `agent.volumes` | Pod volumes; `persistent` ones become a `volumeClaimTemplate` (StatefulSet) or a PVC object (task Job) | addition: volume |
| `agent.files` | A ConfigMap or Secret object in the agent namespace + a `subPath` mount on `agent` | addition: file |
| `agent.access` | NetworkPolicies in both namespaces. Each `from` entry is `agent`, a core capability (its pod selector comes from `Describe()`, e.g. buildkitd in `hive-<id>-build`) or another extension of the same agent (its namespace); only this agent's own pods and namespaces, never another agent's | yes |
| `agent.role`, `agent.serviceAccountToken` | A Role + RoleBinding in the capability's namespace; SA token mount | yes |
| `agent.surfaces` | A Service, Ingress/HTTPRoute and basic-auth Secret per surface in the agent namespace, host-conflict checks | addition: objects; generalizes today's per-surface templates |
| `skill` | The existing `skills` map (ConfigMap + mount) | already generic |

### How additions are applied

The agent's own release is installed with a Helm **post-renderer**
(`action.Install.PostRenderer` / `action.Upgrade.PostRenderer` in
`internal/helmutil`). Helm renders the base chart, hands the manifests to
AgentHive, and applies and stores what comes back, so the release stays
one atomic unit: `helm get manifest` shows the final pod, and rollback
and uninstall cover the extensions' objects too.

```go
// One per attached extension, built from its AgentCapability after templating.
type PodAdditions struct {
    Env            []corev1.EnvVar     // → the agent container
    InitContainers []corev1.Container  // appended after the chart's own
    Sidecars       []corev1.Container
    Volumes        []corev1.Volume
    VolumeClaims   []corev1.PersistentVolumeClaim
    AgentMounts    []corev1.VolumeMount // files → the agent container
    Objects        []*unstructured.Unstructured // ConfigMaps, Secrets, Services, routes in hive-<id>
}

// PostRenderer.Run:
//  1. split the YAML stream into objects;
//  2. find the one workload labelled agenthive.io/role=agent
//     (a StatefulSet, or the task Job) -- exactly one, or it's an error;
//  3. in spec.template.spec, find the container named "agent";
//  4. apply every extension's additions in catalog order;
//  5. append the Objects (namespace forced to hive-<id>);
//  6. validate (below) and join the YAML stream back together.
```

**The contract with the base chart is two markers:** the label
`agenthive.io/role: agent` on the agent workload and the container name
`agent`. Chart tests assert both for every agent type and mode. Nothing
else in the chart's layout is relied on, so the chart can be rearranged
freely.

**Typed only.** There is no free-form patch (JSON patch, strategic
merge, kustomize). A free-form patch could change the agent container's
image, command or `securityContext`, which extensions must not do, and it
would break silently when the chart's layout changes. A new kind of
addition is a Go change, written once.

**Validation, after applying:**

- names are unique: two extensions (or an extension and the chart) using
  the same env var, container, volume or object name is an error naming
  both;
- init containers and sidecars mount only the agent's `workspace` and
  their own volumes (see code-server below), never the agent's other
  volumes or the SA token;
- the agent container's image, command, args, `securityContext` and
  existing mounts are unchanged (checked by comparing with the
  pre-render object);
- the pod still fits the agent namespace's PSA level.

**Order.** Init containers run after the chart's own init containers
(toolchain copy, `ssh-stage`). The repo clone is a pre-install hook Job
that finishes before the pod exists. So the workspace is cloned and the
toolbox is in place when they start; among
extensions, in catalog order. An init container that fails keeps the
agent from starting, and the agent page shows its name and exit message.

**What `helm template` shows.** Rendering the base chart alone no longer
shows extensions. The chart tests in Go run the post-renderer, and the
live result is in `helm get manifest`.

**Core capabilities are unchanged** and keep rendering through their
hand-written templates. Moving one of them to additions later is
possible but not planned.

## Today's extensions as definitions

These four are the acceptance test: each must work with **no
capability-specific code**.

### registry

Moves from the agent namespace into `hive-<id>-registry`.

```yaml
metadata: { name: registry }
spec:
  displayName: Container registry
  shortName: registry
  category: Build & ship
  hiveLabel: REG
  requires: { toolbox: true }
  fleetSettings:
    - { key: image, type: image, default: "docker.io/library/registry:2" }
    - { key: resources, type: resources }
  namespace: { podSecurity: restricted, quota: { storage: 20Gi } }
  chart:
    oci: builtin://registry           # a small chart embedded in the binary
    version: 1.0.0
    values: |
      image: "{{ .fleet.image }}"
      resources: {{ .fleet.resources | toYaml | nindent 2 }}
  agent:
    env:
      - { name: REGISTRY_HOST, value: "registry.{{ .namespace }}.svc:5000" }
    access:
      - { port: 5000, from: [agent, buildkit] }   # buildkitd pushes here (#302)
  skill: { name: registry, content: "…today's skills.registry text…" }
```

`builtin://` refers to a chart embedded in the AgentHive binary, for
built-in extensions that ship their own small chart.

`REGISTRY_HOST` keeps its name. Its value changes from today's
`<release>-registry.hive-<id>.svc:5000` (#302) to the new namespace, so
the move needs an upgrade note telling scripts to read `$REGISTRY_HOST`.
Since #302 the agent's own buildkitd (core, in `hive-<id>-build`) pushes
to this registry, so `access` admits it as well as the agent (`from`,
below). The images in an agent's registry don't move to the new
namespace; upgrade notes say so.

### code-server

A sidecar sharing the agent's workspace, with a web surface and its own
data volume.

```yaml
metadata: { name: code-server }
spec:
  displayName: code-server IDE
  shortName: ide
  category: Dev tools
  hiveLabel: IDE
  compatibility: { modes: [persistent] }
  fleetSettings:
    - { key: image, type: image }
    - { key: resources, type: resources }
  settings:
    - { key: ide, type: surface, label: IDE web UI, password: true, hostSuffix: ide }
  agent:
    sidecars:
      - name: code-server
        image: "{{ .fleet.image }}"
        args: ["--bind-addr", "0.0.0.0:8080", "/workspace"]
        ports: [{ name: http, containerPort: 8080 }]
        env:
          - { name: PASSWORD, value: "{{ .surfaces.ide.password }}" }   # → secretKeyRef
        volumeMounts:
          - { name: workspace, mountPath: /workspace }        # well-known agent volume
          - { name: data, mountPath: /home/coder/.local/share/code-server }
        resources: "{{ .fleet.resources }}"
    volumes:
      - { name: data, persistent: { size: 1Gi } }             # → a volumeClaimTemplate
    surfaces:
      - key: ide
        port: 8080
        signIn: { method: basic, forwardCookies: true }
    podSecurity: restricted                                    # what the sidecar needs
```

`signIn` opts this external page into AgentHive sign-in. `method: basic`
means the page checks the generated surface password from HTTP Basic
credentials. `forwardCookies: true` passes the page's own cookies through,
except cookies whose names start with `__Host-agenthive-`. The declaration
requires a matching `type: surface`, `password: true` setting and a capability
with exactly one surface. The template context exposes
`.surfaces.<key>.auth`, which is `agenthive` only for an external protected
surface and `password` otherwise.

Of the agent's own volumes, an init container or sidecar may mount **only `workspace`**
(read-write), by that name. It can't mount the agent's home, config or
data (login tokens, session history), its credentials (SSH key, registry
logins, env secrets), its skills or config files, the toolbox, or the
service account token. An extension's own volumes (`agent.volumes`) and the
credentials it declares (`agent.envFromCredential`) are always allowed.

### k8s-awareness

Only a skill.

```yaml
metadata: { name: k8s-awareness }
spec:
  displayName: Kubernetes awareness
  category: Kubernetes
  hiveLabel: K8S
  skill: { name: k8s-awareness, content: "…today's text…" }
```

### k8s-sandbox

A namespace with agent rights and no chart. The namespace name stays
`hive-<id>-sandbox`, so existing sandboxes don't move.

```yaml
metadata: { name: k8s-sandbox }
spec:
  displayName: Kubernetes sandbox
  shortName: sandbox
  category: Kubernetes
  hiveLabel: SBX
  requires: { toolbox: true, adminOnly: true }
  fleetSettings:              # today's settings/k8s-sandbox, same defaults
    - { key: quota, type: quota, default: { pods: "10", requests.cpu: "4", requests.memory: 8Gi, limits.memory: 16Gi, requests.storage: 20Gi, pvcs: "10" } }
    - { key: deletePolicy, type: enum, values: [delete, retain], default: delete }   # autoDeleteNamespace
    - { key: podSecurity, type: enum, values: [restricted, baseline], default: restricted }
  namespace:
    podSecurity: "{{ .fleet.podSecurity }}"
    quota: "{{ .fleet.quota }}"
    deletePolicy: "{{ .fleet.deletePolicy }}"
  agent:
    role:
      rules:
        - { apiGroups: ["", apps, batch, networking.k8s.io], resources: ["*"], verbs: ["*"] }
    serviceAccountToken: true
    env:
      - { name: SANDBOX_NAMESPACE, value: "{{ .namespace }}" }
  skill: { name: k8s-sandbox, content: "…today's text…" }
```

(The exact rules are whatever `ensureK8sSandbox` grants today; this is the
shape, not the final rule list. Check the quota default against
`defaultK8sSandboxSettings` when porting.) Changing `podSecurity` today
relabels every sandbox namespace at once (`RelabelSandboxNamespaces`);
as a fleet setting it marks sandbox agents **Update available**
instead, like every other fleet setting.

What `ensureK8sSandbox` does beyond this shape becomes part of the
generic namespace setup, for **every** capability namespace:

- **Ownership:** a namespace that exists but carries another instance's
  `agenthive.io/instance-id` label is an error, never adopted
  (`ErrSandboxNamespaceExists` today);
- **Terminating:** when an old namespace of the same name is still being
  deleted (remove, then add again quickly), wait for it, bounded, then fail
  with "try again in a minute";
- **Precheck:** `POST /api/instances/check` (`CheckCreateAvailable`) checks
  the namespaces of every capability being added, so a collision shows
  in the dialog before it closes (see AGENTS.md).

## Core capabilities

Toolbox, browser, buildkit (after #296) and terminal stay Go types that
render through hand-written chart templates. To join the catalog, the
`Capability` interface gains one method:

```go
// Describe returns the catalog entry: metadata, compatibility,
// requirements, what it adds, its skill and its settings schema.
Describe() CapabilityInfo
```

and `ApplyValues` reads its per-instance settings from
`spec.Capabilities[id]` instead of flat fields. Their fleet-wide settings
(images, resources, Hive label, buildkit's isolation mode from #296, the
toolbox delivery mode) are declared as `fleetSettings` in the same
schema, so the Harness page renders them generically.

Core capabilities can still be **configured** without code: their fleet
settings and their skill text are editable on the Harness page as
today. What needs code is changing *what they do*.

The toolbox's per-agent **image** setting uses the escape hatch
(`ui: { component: "toolbox-image" }`): the dialog shows the chosen image
as a card (name, description, image reference) with **Change**, which
opens a picker over the Harness toolbox images, with the same layout as
the capability picker. Each image needs a description. The public
`comment` key was removed; older saved catalogs are decoded and returned
through `description`.

## Instances: the `capabilities` map

```json
POST /api/instances
{
  "name": "acme-api",
  "agentType": "opencode",
  "mode": "persistent",
  "capabilities": {
    "toolbox":     { "delivery": "copy" },
    "terminal":    {},
    "browser":     { "web": { "external": true, "host": "acme-api-web.hive.example.com", "password": "…" } },
    "buildkit":    { "registryCredentialIds": ["c-123"] },
    "registry":    {},
    "postgres":    { "storage": "10Gi" }
  }
}
```

- **Presence means enabled.** `{}` uses the defaults. There's no
  `enabled: true`.
- **Update is a merge:**
  `PUT /api/instances/acme-api {"capabilities": {"ide": {}, "browser": null}}`
  adds code-server, removes the browser, and leaves the rest alone. A key
  with an object merges into that capability's settings.
- **Write-only settings** (`type: secret`, a surface's `password`) are
  stored in the instance Secret as today and never returned. Responses
  show `"passwordSet": true` instead.
- **Validation:** unknown ids, incompatible agent type or mode, a missing
  toolbox, admin-only capabilities for non-admins, and settings that don't
  match the schema are rejected with `400` naming the capability and key.
  Gating errors (#228) name the capability and setting instead of a JSON
  field.
- **Response** includes, per capability, its resolved settings (secrets
  omitted), its status (`Ready`, `Installing`, `Failed` with a message,
  for extensions with a chart) and whether its definition is newer than
  what the agent runs (`updateAvailable` reason `capability <id> changed`).

The `AgentInstance` CR stores the same map:

```yaml
spec:
  capabilities:
    toolbox:  { delivery: copy }
    browser:  { web: { external: true, host: acme-api-web.hive.example.com } }
    postgres: { storage: 10Gi }
status:
  capabilities:
    postgres: { phase: Ready, namespace: hive-7k2xq9m4bd5t-pg, chartVersion: 16.4.1, definitionGeneration: 3 }
```

### Deprecated flat fields

Removed from the REST API in v0.6.5. Requests that include one of these
properties receive `400`; responses contain only the `capabilities` map.
The Kubernetes CRD schema retains these properties temporarily so old
records survive upgrades and the startup migration can backfill the map.
This schema-only exception is deliberate; removal from the CRD is a later
enhancement after the migration and writer transition are proven safe.

| Flat field | Map |
|---|---|
| `toolboxEnabled: false` | no `toolbox` key |
| `toolsDeliveryMode` | `toolbox.delivery` |
| `browserEnabled`, `browserHost`, `browserPassword` | `browser.web.{external, host, password}` |
| `codeServerEnabled`, `codeServerHost`, `codeServerPassword` | `code-server.ide.{external, host, password}` |
| `opencodeTerminalEnabled`, `opencodeTerminalHost` | `terminal.tty.{external, host}` |
| `buildkitEnabled`, `dockerConfigCredentialIds` | `buildkit.registryCredentialIds` |
| `registryEnabled` | `registry` |
| `k8sSandboxEnabled` (`k8sSandboxNamespace` read-only) | `k8s-sandbox` (namespace in `status.capabilities`) |
| `k8sAwarenessEnabled` | `k8s-awareness` |

Not capabilities, unchanged: image, resources, storage, retention,
runtime class, LLM, `opencodeConfigJson`, repos, task fields, SSH and env
credentials, custom skills, and the agent's own UI host (`ingressHost`,
`serverPassword`).

## Settings schema

Deliberately small, not full JSON Schema:

| Type | Value | UI |
|---|---|---|
| `string`, `bool`, `int` | plain values; `pattern`, `min`, `max` | input, switch |
| `enum` | one of `values` | select or tiles |
| `quantity` | a Kubernetes quantity | input with unit check |
| `image` | repository + tag | two inputs |
| `resources` | requests/limits | the existing resources form |
| `quota` | a ResourceQuota subset | grouped inputs |
| `surface` | `{external, host, password}` | the "External URL" block from the #245 mockups |
| `credentialRefs` | ids of saved credentials, filtered by `credentialType` | picker |
| `secret` | write-only string | password input, never filled back |

Flags on any setting: `default`, `label`, `help`, `adminOnly`,
`createOnly` (locked after creation), `required`.

**Escape hatch:** `ui: { component: "<name>" }` names a frontend
component that renders the whole settings block instead. Only core
capabilities ship such components; an extension with an unknown
component name falls back to the generated form.

## Rendering and lifecycle

All of this runs in the existing `AgentInstance` controller (#140). There
is no separate capability controller.

**Create or Edit**, for each extension being added or changed:

1. Create the namespace `hive-<id>-<shortName>` with PSA labels, quota
   (the definition's, or the Harness default for capability namespaces),
   LimitRange and default-deny NetworkPolicies, plus the `access` rules
   from the agent namespace.
2. Generate missing `secrets` into the instance Secret.
3. If there's a `chart`: pull it, render it with the values template,
   **validate the rendered manifests** (see [Security model](#security-model)),
   then `helm upgrade --install` it into that namespace and wait for
   readiness (bounded by `readiness.timeout`).
4. If there's a `role`: apply the Role and RoleBinding for the agent's
   service account in that namespace.

Then render the agent's own release once: the base chart with the core
capabilities' values, then the post-renderer with every attached
extension's additions (env, init containers, sidecars, volumes, files,
surfaces), and skills through the existing `skills` map. The agent starts
only after its extensions' charts are ready, which matters for task mode.

The agent namespace's PSA level is the strictest level that fits every
attached capability: `restricted` by default (#291), `baseline` if a core
capability or an extension's init container or sidecar needs it. (Not
built: the agent namespace is always `restricted`. #1441 adds `baseline`.)

**Remove** an extension: uninstall its release, delete its namespace
(`deletePolicy: retain` keeps it, like the sandbox's
`autoDeleteNamespace` today), drop its additions and re-render the agent.

**Task mode.** A task agent's extensions are installed before its Job
starts and **keep running after the task ends**, until the agent itself
is deleted, so their state can still be inspected next to the task's
output and workspace. (Sidecars still stop with the Job, as the browser
does today.) A finished task agent that keeps extensions therefore keeps
using their resources; the agent page shows which extensions are still
running.

**Delete** the agent: every capability namespace goes with it, following
each capability's `deletePolicy` and the agent's volume retention.

**Update (#292).** An agent records, per capability, the definition
generation and chart version it was rendered with. A changed definition
or fleet setting makes the agent show `Update available` with the reason
`capability <id> changed`; **Update** re-runs the steps above. Nothing
changes on running agents until then.

**Health.** An extension's release status shows on its Hive hex (red when
failing) and on the agent page, with the Helm error.

## Where definitions live

- **Extensions** are `AgentCapability` objects in AgentHive's namespace.
  Admins manage them with `kubectl apply` or the Harness page (which uses
  the same API).
- **Built-in extensions** (registry, code-server, k8s-awareness,
  k8s-sandbox) ship as YAML embedded in the binary. On startup AgentHive
  creates any that are missing, annotated with the hash of the built-in
  version it seeded.
- **On upgrade**, a built-in whose object still matches its seeded hash is
  updated to the new built-in. One an admin changed keeps the admin's
  version; Harness shows "newer built-in available", a diff, and **Reset
  to built-in**.
- **Validation.** Saving through the API dry-runs the definition against a
  sample instance (templating, chart pull and render, manifest checks) and
  rejects it with the errors. An object applied with `kubectl` is
  validated by the controller instead: an invalid one gets a
  `Valid=False` condition, isn't offered in the catalog, and agents using
  it keep their last good render and show why they can't be updated.
- **Export and import** between installs is plain `kubectl`: definitions
  are ordinary Kubernetes objects, so
  `kubectl get agentcapability <id> -o yaml` exports one and
  `kubectl apply -f` imports it (validated like any other change). There's
  no dedicated export/import feature. A definition's chart is referenced by
  OCI URL, so the target install only needs to reach that registry (or a
  mirror), and any `credentialRef` must point to a credential that exists
  there.
- **Deleting** a definition that agents still use is blocked by a
  finalizer (`agenthive.io/in-use`) until none do; the API refuses it
  with the list of agents.
- **Core capabilities** have no object. Their entries come from
  `Describe()`. Their fleet settings stay in the AgentHive settings store
  as today.

## Security model

**Who:** only admins create, edit or delete capability definitions.
Owners can only attach capabilities from the catalog (and only those not
marked `adminOnly`, #228).

**What an extension can and can't do:**

| Can | Can't |
|---|---|
| Install a chart into **its own** namespace `hive-<id>-<shortName>` | Create anything cluster-scoped or in any other namespace |
| Run pods there at PSA `restricted` or `baseline` | Run privileged pods, anywhere |
| Give the agent rights **inside its own namespace** (`agent.role`) | Grant RBAC on anything that already exists, or ClusterRoles |
| Add env vars, credential references, a skill to the agent | Read the agent's config, credentials or SA token from a sidecar |
| Add init containers and sidecars to the agent pod (admin-defined), within the agent namespace's PSA level, mounting only the agent's `workspace` plus their own volumes | Change the agent container itself (image, command, args, security context, existing mounts); only typed additions (env, file mounts) reach it |
| Expose web UIs through AgentHive's surfaces (routing, basic auth, host-conflict checks) | Expose Services as LoadBalancer or NodePort, or create its own Ingress/HTTPRoute |
| Receive secrets AgentHive generates | Have AgentHive read Secrets back from its namespace |

Anything beyond this has to be a core capability, reviewed as code.

**Chart validation.** Every rendered manifest, checked at save time (dry
run) and again at install time:

- namespaced kinds only, all in the target namespace (a manifest with a
  different `metadata.namespace` is an error, not rewritten);
- kinds on an allowlist: Deployment, StatefulSet, Job, CronJob, Pod,
  Service (ClusterIP/headless only), ConfigMap, Secret,
  PersistentVolumeClaim, ServiceAccount, PodDisruptionBudget,
  HorizontalPodAutoscaler. Notably not DaemonSet, Ingress, HTTPRoute,
  Role, RoleBinding, NetworkPolicy or any cluster-scoped kind;
- no Helm hooks that create disallowed kinds;
- DaemonSets and Ingress/HTTPRoute are refused outright, not just left
  off the allowlist: a chart that needs a web UI declares a surface
  instead, and AgentHive creates the route;
- pods are left to PSA admission on the namespace, which rejects
  privileged pods regardless of what the chart renders.

**Chart source.** A user chart is always pulled from an OCI URL at a
pinned version (and digest, if given), with an optional saved registry
credential. There's no HTTP-repo or upload path. In an air-gapped
cluster, the admin mirrors the chart into a reachable OCI registry
(`helm push` or `crane copy`) and points the definition at the mirror.

**Install identity.** Charts are installed with AgentHive's own service
account. The validation above is the only barrier, so saving a definition
with a chart shows a clear warning: *this chart runs with AgentHive's
rights in your cluster; you are responsible for what it does.* This is a
deliberate trade-off for simplicity (see [Alternatives](#alternatives-considered)).

**Secrets** flow one way, from AgentHive into the chart and the agent.

**Network:** each capability namespace starts default-deny. The agent gets
egress to the declared `access` ports only; the capability gets no
ingress from anything else. Blocking its egress unless the definition
declares it isn't built yet (#1440).

All of this goes into `docs/security.md` when implemented.

## UI

- **Create/Edit dialog:** the Capabilities step from the #245 mockups
  (Added list, **+ Add capability** picker with search and categories,
  **View** with full details and the skill). It renders from
  `GET /api/capabilities` and the settings schema.
- **Harness → Capabilities** becomes the catalog: the same searchable list
  with categories, tier and source badges, and per entry a detail page
  with its description, fleet settings, skill (view and edit) and, for
  extensions, the definition (form and YAML), validation result, "newer
  built-in available" and the agents using it. A **Capability namespaces**
  setting holds the default ResourceQuota and LimitRange applied to every
  capability namespace whose definition doesn't set its own quota. **New capability** opens an
  empty definition with the responsibility warning when a chart is set.

Mockups: the Harness catalog's are in [`docs/design/191/`](191/README.md)
and the dialog's in `docs/design/245/`. The custom-capability screens
(New capability, the PostgreSQL and Corporate VPN examples) show how
#192 will work; #191 itself ships the catalog with built-ins only.

## Migration

1. **CRDs.** Add `spec.capabilities` and `status.capabilities` to
   `AgentInstance` (in `v1alpha1`, no conversion webhook) and the new
   `AgentCapability` CRD.
2. **Seed** built-in extension definitions on startup.
3. **Instance CRs** are rewritten at startup from flat fields to the map
   (same pattern as the v0.4.0 ConfigMap→CR migration). The fingerprint is
   computed from the rendered values, which don't change, so migration
   alone never marks agents as behind.
4. **Registry moves** from the agent namespace to `hive-<id>-registry` on
   each agent's next **Update** (images in it are not carried over), the
   same way #296 moves buildkitd. Upgrade notes say so.
5. **Sandbox** keeps its namespace name and objects; ownership moves from
   `ensureK8sSandbox` to the generic code.
6. **The main container becomes `agent`** everywhere (opencode's
   `opencode`, the task Job's `task`). There's no compatibility with the old
   names: `shell.go` and `configsave.go` look only for `agent`. An existing
   opencode agent gets the new name on its next **Update** (the pod
   restarts). Until then its terminal and Save config don't work. Task
   Jobs are created per task, so they pick it up by themselves. Upgrade
   notes say so, including for scripts that run `kubectl exec -c opencode`.
   (The StatefulSet's own `legacyWorkloadName` is a separate thing and
   stays.)
7. **Fleet settings** move into per-capability fleet settings. The former
   alias routes are removed; core skill edits use
   `PUT /api/capabilities/{id}/skill`. Buildkit isolation has a narrow
   user-readable endpoint at `/api/capabilities/buildkit/isolation`.
8. **Docs:** `docs/api.md`, `agentic-install.md`, `agentic-upgrade.md`,
   `docs/security.md`, `docs/ui-guide.md`, `docs/architecture.md`.

The REST removal release is a `feat!` with upgrade notes for API clients.
The CRD storage fields remain temporarily for upgrade compatibility and
will be removed in a separate follow-up after migration safety is established.

## Phasing

Each step is a sub-issue of #191. Steps 1–7 ship together in the next
release; 1 and 2 can run in parallel. Step 8 (Telegram) is postponed
(maintainer, 2026-11-24) and isn't planned for a release yet. Step 9
ships in v0.6.5 by maintainer decision (2026-11-28), ahead of the previous
two-minor-release window. The CRD schema cleanup is deferred until a safe
migration and writer transition are established.

1. **#322 Post-renderer and typed additions:** the two markers in the base
   chart (`agenthive.io/role: agent`, container `agent` for every agent
   type and mode, with the rename above), the post-renderer in
   `internal/helmutil`, the addition types (env, init containers,
   sidecars, volumes, files, objects) with their validation, and chart
   tests that run it. Nothing uses it yet, so the only behavior change is
   the container rename.
2. **#323 Catalog API for core:** `Describe()`, `GET /api/capabilities`,
   settings schema types, fleet-settings endpoints with aliases.
3. **#324 `capabilities` map** in the CR and API, flat fields as aliases,
   startup migration, gating by capability.
4. **#325 `AgentCapability` CRD**, seeding, validation, finalizer, status;
   extension rendering without charts (additions from phase 1, the
   generic surface, skills). Port **k8s-awareness** and **code-server**
   (code-server's surface moves from its hand-written templates to the
   generic one).
5. **#326 Capability namespaces and charts:** namespace setup, `builtin://`
   charts, manifest validation, install/upgrade/uninstall, readiness,
   health. Port **registry** and **k8s-sandbox**.
6. **#327 Harness catalog** UI ([mockups](191/README.md)): the list, detail
   pages, fleet settings, skill editing, and definition editing for the
   built-in extensions (diff and **Reset to built-in**). Toolbox images
   get a description.
7. **#245 Create/Edit dialog.**
8. **#189 First new extension:** Telegram, and with it the `backend`
   section if it needs one.
9. **#328 Removal** of the flat fields and alias endpoints (`feat!`), after two
   minor releases.

**Later, #192: user-defined capabilities.** The steps are in
[Custom capabilities](custom-capabilities.md#work-plan): skills and
sidecars first, OCI charts with pull credentials and the responsibility
warning later. Until #192,
AgentHive accepts only the built-in definitions it seeds: any other
`AgentCapability` object gets `Valid=False` (reason
`CustomCapabilitiesNotEnabled`) and isn't offered in the catalog.

## Open questions

None at the moment.

Decided since the first draft: charts only from OCI and never DaemonSets
or their own Ingress; task agents keep their extensions until deleted; a
Harness default quota for capability namespaces; sidecars mount only
`workspace`; export/import is plain `kubectl` (below); extensions reach
the agent pod through typed additions applied by a post-renderer, not
chart slots, and those include init containers (2026-11-24); the main
container is `agent` everywhere, with no compatibility for the old names
(2026-11-24); the registry is an extension and `access` takes a `from`
list so buildkit can reach it (2026-11-24).

## Alternatives considered

- **Keep flat fields, describe them with metadata** (catalog as a layer
  over today's fields). No migration, but user-defined capabilities would
  need a second shape later, and the breaking change would come when
  there are more API clients (#288 API keys, #105, #186).
- **Generic slots in the base chart** (`extensions.agentEnv`,
  `extensions.sidecars`, … looped over in `statefulset.yaml` and
  `task-job.yaml`; the first draft of this note). Works, but the chart
  has to know about extensions, every new kind of addition is a template
  change in both workload files, and the per-agent-type duplication in
  those files grows. Replaced by the post-renderer (2026-11-24).
- **Free-form patches** (JSON patch, strategic merge, kustomize) applied
  by the post-renderer. Most flexible, but a patch can change the agent
  container's image or security context, and it depends on the chart's
  internal layout. Rejected in favor of typed additions.
- **Injecting template files into the loaded chart** (`chart.Templates`).
  Can only add new objects, not change the agent pod, and gives an
  extension full Helm templating inside the agent release. Rejected; the
  post-renderer adds objects too.
- **A subchart or separate release per capability inside the agent
  namespace.** Works only for standalone services; a subchart can't add a
  container to the agent's StatefulSet, and N releases per agent split
  the atomic upgrade.
- **A separate capability controller** (its own Deployment). Two control
  loops would change the same pod and namespace. Only capabilities with
  runtime behavior need a process of their own, and those get the
  `backend` section.
- **Raw manifests in the agent namespace** (an earlier draft of the
  extension format). Replaced by charts in their own namespace: easier to
  reuse existing charts, and PSA and quota on a separate namespace bound
  what a capability can do.
- **Installing charts with an impersonated, namespace-scoped service
  account.** The API server would reject anything outside the namespace
  even if validation missed it. Not chosen for now in favor of validation
  plus an explicit responsibility warning; it can be added later without
  changing the format.
- **Built-in definitions embedded only** (changing one needs a release).
  Rejected: it contradicts goal 1.
- **HTTP chart repositories or uploading a chart `.tgz`** into AgentHive.
  Rejected: one source (OCI) keeps pulling, credentials, pinning and
  digests uniform, and air-gapped installs already run an OCI registry
  for their images.
- **Full JSON Schema** for settings. More than the UI needs, and harder to
  render well; the small schema plus a component escape hatch covers
  every current capability.


## Built-in code-server inheritance exception

Only the built-in `code-server` capability may request the typed `InheritAgentContainer` addition. The server sets it only when the per-instance `inheritAgentConfig` setting is enabled and the live capability spec hash matches the embedded built-in spec. Capability definitions cannot request this field through their CRD. The post-renderer copies the actual rendered agent environment and selected mounts to the IDE sidecar while retaining the sidecar's own ports, probes, resource limits and security context. Ordinary sidecar volume restrictions apply when the setting is off.
