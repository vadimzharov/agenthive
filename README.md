# AgentHive

A control plane for running coding-agent instances ([opencode](https://opencode.ai),
Claude Code, [Codex CLI](https://developers.openai.com/codex)) in a
Kubernetes cluster: an admin UI + REST API (`agenthive`) that deploys
each configured agent as its own Helm release of
[`charts/agenthive-instance`](charts/agenthive-instance), in its own isolated
namespace, on demand -- either as an always-on instance with its own UI, or
as a one-time task that runs a given instruction to completion and exits
(`mode: task`, see "Task mode" below).

This is the multi-tenant control plane sitting on top of what was
previously a single, hand-`helm install`ed opencode deployment (see
[opencode-docker](../opencode-docker)'s `helm/` chart, which
`charts/agenthive-instance` here started as a copy of). Changes to the chart
in this repo are local to this repo and don't flow back to opencode-docker.

## Architecture

```
                 ┌─────────────────────────┐
  admin  ──────► │  agenthive (1 pod)       │
  (UI)           │  web/  + REST API        │
                 │  internal/instances:     │
                 │   - Store (ConfigMaps)   │
                 │   - Provisioner          │
                 └────────────┬─────────────┘
                               │ client-go          │ Helm SDK
                               ▼                     ▼
                 namespace per instance     helm release per instance
                 (quotas, NetworkPolicy,    (charts/agenthive-instance,
                  ssh/env Secrets)           embedded in the binary)
```

- **No reconcile loop / no CRD.** Every operation (`Create`/`Update`/
  `Delete`) is a synchronous, command-driven sequence of Kubernetes API
  calls + one Helm action, triggered by an HTTP request. This is
  deliberately simpler than a full operator (no controller-runtime, no
  leader election, no CRD to install) -- reasonable for an admin-driven tool
  provisioning a handful-to-dozens of instances, not a self-healing
  requirement against hundreds of tenants editing things with `kubectl`
  behind AgentHive's back. If drift ever becomes a real problem, the
  natural next step is turning `instances.StoredSpec` into a real CRD and
  adding a reconcile loop on top of the same `Provisioner` methods.
- **"The cluster is the database."** AgentHive's own desired-state
  record for each instance is a `ConfigMap` in its own namespace (see
  `internal/instances/store.go`), not a separate DB to run/back up/migrate.
  `kubectl get configmap -n agenthive` gives you the full
  inventory even if the UI is down.
- **Secret material never round-trips through AgentHive's own
  storage.** An admin-supplied SSH key or env secret is written once,
  directly into a Kubernetes `Secret` in the target namespace (see
  `internal/instances/secrets.go`), and the stored spec only remembers
  *that* it's configured (`hasSshKey: true`, `envSecretKeys: [...]`), never
  the value. Rotating a key is "upload a new one", not "edit the old
  value" -- there's nowhere AgentHive could show you the old value from.
- **Credentials library.** SSH deploy keys and env-var bundles (`GH_TOKEN`,
  a LiteLLM API key, ...) are created once by name (`internal/credentials`,
  "Credentials" button in the UI) and attached to any number of instances
  by reference -- the raw value is typed once, not re-pasted per instance.
  Actual values live as a Secret in AgentHive's own namespace; attaching
  a credential to an instance copies its current value into that instance's
  own ssh/env Secret at create/update time. Deleting a credential still in
  use by an instance is blocked (409, naming which instance) rather than
  silently breaking that instance's next edit. See `internal/credentials`'s
  package doc comment for the security tradeoff this introduces (AgentHive's
  own namespace is now a standing store of secret material, not
  just a pass-through).
- **The agenthive-instance chart is embedded in the binary**
  (`charts/embed.go`, via `go:embed`), extracted to a temp dir at startup
  and loaded with Helm's chart loader. AgentHive ships as one binary +
  the static `web/` assets -- no separate chart ConfigMap/volume to keep in
  sync with the binary.
- **code-server sidecar (optional, opt-in).** A second container in the
  same pod, sharing the `workspace` PVC with opencode, gives a human a real
  VS Code UI on the exact files opencode is editing -- see
  `charts/agenthive-instance/values.yaml`'s `codeServer` block. Off by
  default (`codeServerEnabled` checkbox in the UI, unchecked); turning it
  on for an *existing* instance can fail the next Helm upgrade, since
  Kubernetes won't let a StatefulSet's `volumeClaimTemplates` change after
  creation -- decide at create time if you can. Exposed via its own
  hostname (`codeServerHost`), not a path under the main UI's host.
- **Instance exposure uses HTTPRoute, not classic Ingress**, whenever
  `ProvisionerConfig.GatewayParentRefs` is configured (the agenthive
  chart's `instanceDefaults.gatewayParentRefs`). `buildValues` in
  `internal/instances/provisioner.go` explicitly toggles `ingress.enabled`
  off whenever it sets `httpRoute.enabled` on, since the chart's own
  `ingress.enabled` defaults to `true` (meant for a standalone
  `helm install`, no AgentHive involved) and would otherwise collide
  with httpRoute. The chart still supports plain `ingress.enabled=true` as
  a fallback when `GatewayParentRefs` is left empty.
- **buildkitd support (optional, opt-in).** `charts/agenthive-instance`'s
  own `buildkit`/`skills.buildkitd` blocks -- carried over unchanged from
  opencode-docker's chart -- bundle a buildkitd Deployment+Service+PVC in
  the instance's namespace and point opencode's `BUILDKIT_HOST` at it, so
  it can `buildctl build --push` despite having no docker/podman itself.
  Off by default (`buildkitEnabled` checkbox in the UI); unlike
  codeServer, safe to flip either direction on an existing instance --
  buildkitd's cache PVC is a plain standalone PVC, not a StatefulSet
  `volumeClaimTemplate`. Enabling it raises that one instance's namespace
  from Pod Security Standard `baseline` to `privileged` enforcement (see
  `ensureNamespace`'s doc comment in `internal/instances/namespace.go`):
  buildkitd's bundled qemu-binfmt initContainer and the buildkitd
  container itself both need `hostPID` + privileged containers to do their
  job, the same requirement upstream BuildKit's own k8s manifests have,
  and the same thing opencode-docker's own chart already needed of
  whatever namespace *it* ran in (which applies no Pod Security
  restriction of its own at all). There's no PSS level that permits
  privileged containers while still restricting everything else baseline
  does; that granularity needs a policy engine (OPA/Gatekeeper, Kyverno),
  not the built-in admission controller. The ceiling only rises for that
  one instance's own namespace, not cluster-wide.

  Getting this working against the real cluster surfaced two bugs in the
  isolation model added for this repo (neither existed in the original,
  no-NetworkPolicy opencode-docker chart): the `baseline` PSS enforcement
  above blocked buildkitd's privileged pod outright (fixed by the
  conditional enforcement level), and even after that, the default-deny
  `NetworkPolicy` blocked opencode's own same-namespace calls to
  buildkitd's port 1234 (fixed by a third NetworkPolicy,
  `allow-buildkitd-from-same-namespace`, scoped to same-namespace traffic
  only -- buildkitd's build socket has no auth of its own). Both were
  caught by actually creating a test instance with `buildkitEnabled: true`
  and running `buildctl debug workers` from inside the opencode container
  before trusting it -- it came back listing emulated multi-arch
  platforms, confirming the whole chain really works, not just that the
  pod reached `Running`. A third bug (ClusterRole missing `update` on
  `namespaces` -- `ensureNamespace` now patches PSS labels on an existing
  namespace, not just creates new ones) surfaced the same way: toggling
  `buildkitEnabled` off on that same running instance 400'd until the
  ClusterRole was fixed. The skill ConfigMap teaching opencode how to use
  `buildctl` (`skills.buildkitd.enabled`, tracks the same toggle in
  `buildValues`) was separately verified by `cat`-ing `SKILL.md` out of a
  live pod in both the on and off states, not just rendered chart YAML.
- **buildkitd support extended to Claude Code (parity, not a new
  toggle).** Enabling `buildkitEnabled` already set `BUILDKIT_HOST` on
  both agent-type branches of the StatefulSet, but only the opencode
  branch actually got `buildctl` (a client CLI, bundled in
  opencode-container) and the skill ConfigMap teaching it how to use the
  daemon -- for Claude, the env var pointed at a real buildkitd with
  nothing able to reach it. Fixed on both sides: `agents/claude/Dockerfile`
  now installs Alpine's `buildctl` package (the client only, no daemon --
  same binary opencode-container bundles), and the chart's claude
  container branch in `templates/statefulset.yaml` now also mounts the
  same `skills.buildkitd` ConfigMap, at `~/.claude/skills/buildkitd`
  instead of opencode's `~/.config/opencode/skills/buildkitd` -- Claude
  Code's own skill-discovery convention, not a new mechanism. The
  `SKILL.md` content itself needed no agent-specific fork: it was already
  written in Claude Code's own frontmatter format and contains nothing
  opencode-specific. Also mounted the `dockerConfigSecretName` registry-
  credentials Secret into the Claude container the same way, at
  `~/.docker` (buildctl's default config lookup follows `$HOME`, and
  Claude's image sets `HOME=/home/claude`) -- without it, a push from
  Claude to anything requiring auth would silently have no credentials to
  use. The underlying principle going forward: a "service" added to this
  chart (buildkitd today, a bundled container registry next) should
  reach every supported agent type through the same env var + skill/doc
  pattern, not get wired into one branch and forgotten for the others.
- **Bundled container registry (optional, opt-in, agent-agnostic from the
  start).** `registry.enabled` adds a plain `registry:2` (the official
  Docker Registry image) Deployment+Service+PVC to the instance's
  namespace -- no Ingress/HTTPRoute of its own, reachable only from
  inside that namespace over `REGISTRY_HOST` (a ClusterIP Service DNS
  name), exactly like buildkitd's own `BUILDKIT_HOST`. It's a default
  `buildctl` push target for when no other registry is configured (the
  alternative being `dockerConfigSecretName`, an existing authenticated
  registry) -- independent of `buildkitEnabled`, though only useful
  alongside it in practice. Needs no new RBAC (Deployment/Service/PVC
  were already granted for buildkitd) and no PSS escalation (unlike
  buildkitd, it's a plain unprivileged HTTP server, fine under this
  namespace's default `baseline` enforcement). A fourth NetworkPolicy
  (`allow-registry-from-same-namespace`, same shape as buildkitd's own)
  lets same-namespace pods reach its port 5000 despite the default-deny.
  Wired into both agent-type branches of the StatefulSet from this
  commit, not opencode-first-then-backfilled the way buildkitd was: a
  `skills.registry` skill (Claude Code's `~/.claude/skills/registry`,
  opencode's `~/.config/opencode/skills/registry`) tells the agent where
  `REGISTRY_HOST` is and that `registry.insecure=true` (buildctl) /
  `--insecure` (crane) are required since this registry has no TLS --
  verified against a real `registry:2` + `buildkitd` locally before
  writing that into the skill doc, since getting BuildKit's exact image-
  exporter attribute name wrong would have shipped a skill that
  confidently tells the agent to do something that fails. Also added
  `crane` to `agents/claude/Dockerfile` alongside `buildctl` -- a gap in
  the earlier buildkitd-for-Claude work, since the buildkitd skill's own
  verification step already assumed `crane` was available.
- **Kubernetes sandbox: admin access to a separate namespace (optional,
  opt-in, agent-agnostic from the start).** `k8sSandboxEnabled` +
  `k8sSandboxNamespace` grant this instance's agent `admin` ClusterRole
  access to one admin-chosen namespace, reached over the standard
  in-cluster API (no kubeconfig -- the token's already auto-mounted,
  confirmed against a real cluster with both `kubectl` and a raw `curl`
  fallback) -- for deploying/testing manifests against a real cluster,
  not a local kind/minikube. Several deliberate design choices here,
  each raised and agreed on before building any of it:
  - **A dedicated `agent-sa` ServiceAccount** (`templates/
    agent-serviceaccount.yaml`), wired onto just the agent container via
    `serviceAccountName` -- not this namespace's generic `default` SA,
    which buildkitd's and the registry's own pods (same namespace) also
    run as. Granting `default` anything would've silently handed them
    the same access too, for no reason.
  - **PSS `baseline` on the sandbox namespace, always** -- not
    `privileged` the way this instance's own namespace gets when
    `buildkitEnabled`. `admin` lets the agent create arbitrary Pods in
    it; without a PSS ceiling, that's a straightforward path to a
    privileged/hostPath/hostNetwork Pod and a node breakout, a much
    bigger blast radius than anything else this project allows an agent
    to do today.
  - **A fleet-wide, Settings-configurable ResourceQuota**
    (`AgentSettingsStore.GetK8sSandboxSettings`/`SetK8sSandboxSettings`,
    same `agent-settings` ConfigMap) on every sandbox namespace -- without
    one, this feature would be a trivial way to dodge the quota every
    instance's own namespace already enforces. Unlike `StorageClassName`,
    a quota change in Settings isn't snapshotted at creation: it re-
    applies to an already-enabled sandbox on that instance's next Update,
    since a ResourceQuota object itself isn't immutable the way
    `volumeClaimTemplates` is.
  - **Namespace name is create-only, hard refusal on collision.**
    `ensureK8sSandbox` 409s (`ErrSandboxNamespaceExists`) if the chosen
    name already exists -- covers another instance's own namespace,
    AgentHive's own namespace, anything -- rather than silently
    granting `admin` over something AgentHive doesn't actually own.
    `Update` refuses to rename it while enabled for the same reason
    changing it in place is messy; the supported path is disable (which
    tears down the RoleBinding, and the namespace itself if the
    fleet-wide auto-delete setting says to) then re-enable with a new
    name.
  - **The Kubernetes RBAC "escalation" check needed a specific grant,**
    not just "add rolebindings permission": AgentHive's own
    ClusterRole has nothing like `admin`'s own permissions, so the API
    server refuses to let it create a RoleBinding *to* `admin` unless it
    also holds `bind` on that specific ClusterRole
    (`resourceNames: ["admin"]`) -- added deliberately narrow, not the
    broader `escalate` verb some guides reach for instead.

  Verified live end to end, not just rendered chart/RBAC YAML: created a
  real Claude instance with this enabled, confirmed the RoleBinding/
  quota/PSS labels landed, then from inside the agent container ran
  `kubectl run` in the sandbox namespace (succeeded) and `kubectl get
  pods -n default` / `-n <its own instance namespace>` (both correctly
  Forbidden). That first real `kubectl run` also caught a real gap this
  review hadn't: a ResourceQuota alone makes Kubernetes require every Pod
  to declare cpu/memory requests/limits explicitly, which a plain
  `kubectl run` with no `--requests`/`--limits` doesn't do -- fixed by
  also applying a LimitRange with default values (same ones this
  instance's own namespace already uses) alongside the ResourceQuota,
  then re-verified the same `kubectl run` succeeded. Deleting that same
  test instance caught a second real gap: the ClusterRole's new
  `serviceaccounts` grant only had `get`/`create`/`update`, not
  `delete` -- Helm's own uninstall tries to delete `agent-sa` as part of
  tearing down the release, and 403'd on exactly that. Added `delete`
  and re-verified the instance (and its sandbox namespace) deleted
  cleanly.
- **One-time repo clone (optional, create-only).** Setting `repos`
  (`[{url, ref}]`, SSH URLs only -- issue #22) on `CreateRequest`
  git-clones those repos into `workspace` once. A single repo lands in
  `/workspace` itself unless `cloneIntoSubdir` is set; two or more each
  land in `/workspace/<repo-name>`. An SSH credential is required and is
  used for every repo. The legacy single `repoUrl`/`repoRef` pair is still
  accepted and folded into `repos`. Saved repositories for the UI's picker
  live at `GET/POST/PUT/DELETE /api/repositories`. Cloning runs via
  `charts/agenthive-instance/templates/
  clone-job.yaml` -- a Helm **pre-install hook** Job, not an initContainer:
  an initContainer re-runs on every pod restart/reschedule (wrong for
  "only once, ever"), where a pre-install hook is tied to the Helm install
  lifecycle event itself and simply never fires again on a later
  `helm upgrade` -- exactly the "one-time, at creation only" semantics
  asked for, with no idempotency-guard code needed to fake it. There's
  deliberately no `UpdateRequest` equivalent (the field doesn't exist
  there at all) and no way to re-trigger or undo it short of recreating
  the instance -- the UI hides the whole section once you're editing
  rather than show inputs that would silently do nothing.

  Making a pre-install hook actually work against a StatefulSet's
  ReadWriteOnce `workspace` volume took two real fixes, both caught by
  actually creating a test instance and clone-of a real public repo
  (`github.com/octocat/Hello-World`), not by reading the rendered YAML:
  (1) `workspace` has to become a **standalone PVC** when `cloneRepo` is
  used, instead of the normal StatefulSet `volumeClaimTemplate` -- the
  clone Job has to mount it *before* the StatefulSet's own pod ever
  exists, since most CSI drivers refuse two pods mounting the same RWO
  volume at once, and a volumeClaimTemplate-provisioned PVC doesn't even
  exist until the StatefulSet itself does. (2) that standalone PVC then
  had to become a pre-install hook **itself** (`hook-weight: "-5"`,
  ordered before the Job's default `"0"`) -- Helm only creates *plain*
  (non-hook) resources after every pre-install hook has already run, so a
  plain PVC would still not exist yet when the Job tried to mount it, the
  same chicken-and-egg problem one level up. `buildValues` sends
  `cloneRepo.enabled`/`url`/`ref` from the stored spec on every Install
  *and* Upgrade call (not just the original Create) specifically so a
  later edit's `helm upgrade` keeps rendering `workspace` the same way --
  otherwise Helm would see the StatefulSet's `volumeClaimTemplates` shape
  change mid-lifetime and reject it as the same kind of immutable-field
  violation documented for `codeServer.enabled` above. Also needed:
  `install.Timeout`/`upgrade.Timeout` (previously `0`, meaning
  unbounded) set to 5 minutes in `internal/helmutil/installer.go` --
  Helm waits for pre-install hook Jobs synchronously regardless of the
  unrelated `Wait` flag, so a stuck clone (bad URL, hung auth, unreachable
  host) would otherwise hang the whole `Create` HTTP request forever.

  A later, independent round of fleet-wide `StorageClass` changes (NFS
  for the fleet's original default, switched to a block/iSCSI CSI driver
  afterward) surfaced a chain of five more bugs in this same Job, none of
  which NFS's own more-permissive defaults had ever exercised: (1) the
  skip-check (`ls -A` non-empty) treated a freshly-formatted block
  volume's own `lost+found` entry as "already cloned" and silently
  skipped the real clone -- exiting `0` either way, so Helm's own
  `hook-succeeded` cleanup made it look like it had worked; fixed by
  checking for `/workspace/.git` specifically. (2) The Job had no `git`
  at all once the *vendor* image became the real default (it bypasses
  the entrypoint, and the old custom image's baked-in `git` was the only
  reason this had ever worked) -- fixed by adding the same
  `agent-tools-copy` initContainer the main container already uses. (3)
  That initContainer's own `cp -a` then failed to preserve root ownership
  under the Job's pod-level `runAsUser/runAsGroup: 1000` -- fixed with a
  per-container `securityContext` override back to uid/gid `0`, same as
  the main container's own init container has no such override at all.
  (4) `git clone` itself refuses a non-empty target directory -- even
  just `lost+found` -- so cloning straight into `/workspace` still failed;
  fixed by cloning into a scratch directory first, then `cp -a`-ing its
  contents (including `.git`) up into `/workspace`. (5) That `cp -a` then
  hit `Permission denied`, because the Job's pod had no `fsGroup` --
  NFS's own permissive root-directory defaults had been masking this the
  whole time; fixed by adding `fsGroup: 1000`, the same reasoning the
  main StatefulSet's own pod-level `fsGroup` already documents. Each of
  the five was found and fixed one at a time against a real disposable
  instance on the actual block/iSCSI StorageClass (a small public repo,
  to stay independent of any SSH/credential setup), not inferred from
  reading the YAML -- confirmed at the end with a real `git log`/`cat`
  inside a freshly cloned workspace, not just "the Job reached
  Completed."
- **LiteLLM (or any OpenAI-compatible proxy) as a pre-configured
  provider.** `litellmBaseUrl`/`litellmModels` on `CreateRequest`/
  `UpdateRequest` generate the actual `provider.litellm` block of
  opencode.json server-side (`buildOpencodeConfigJSON` in
  `internal/instances/opencode_config.go`) -- the
  `@ai-sdk/openai-compatible` shape documented at
  <https://opencode.ai/docs/providers/> and in LiteLLM's own opencode
  integration guide, cross-checked against both rather than
  reconstructed from memory, since getting this schema wrong would mean
  shipping an instance that *looks* configured but silently can't reach
  its model. This is injected into (not a replacement for) whatever the
  admin also wrote in the free-form `opencode.json` textarea: fleet-
  manager parses that as JSON, overwrites just the `provider.litellm`
  key, and re-serializes -- every other top-level key (agents,
  instructions, other providers) the admin wrote survives untouched.
  The generated config always references the API key as
  `{env:LITELLM_API_KEY}` (opencode's own env-var-substitution syntax);
  there's deliberately no dedicated `LiteLLMAPIKey` field or secret path
  for it -- the admin attaches an env credential literally named
  `LITELLM_API_KEY` through the *existing* credentials-library
  mechanism (`EnvCredentialNames`) instead of AgentHive growing a
  second, parallel way to get one more secret into the container.
  There's deliberately no separate "enabled" flag either -- `codeServer`/
  `buildkit` have one because they gate real infrastructure (containers,
  PVCs, a namespace's Pod Security level) where a standing on/off switch
  independent of other fields earns its keep; this is just config
  content, where a separate checkbox was a pure footgun. Confirmed
  against a real instance: an admin filled in `litellmBaseUrl`/
  `litellmModels` through the UI but left the (then-existing) enabled
  checkbox unchecked, and got no `opencode.json` at all with no obvious
  reason why. A non-empty `litellmBaseUrl` is now both necessary and
  sufficient.
- **Platform-level LiteLLM endpoints (Settings), selectable in the create/
  edit-instance form, available to both agent types.** Previously
  `litellmBaseUrl`/`litellmModels` were the *only* way to configure this --
  typed by hand, per instance, every time. `AgentSettingsStore.
  GetLiteLLMEndpoints`/`SetLiteLLMEndpoints` now let an admin pre-register
  named endpoints (`name`/`baseUrl`/`models`) once in Settings, stored as
  one JSON-encoded array under a single key in the existing
  `agent-settings` ConfigMap -- unlike every other key there (one flat
  scalar per setting), this is genuinely list-shaped, admin-managed data,
  so a JSON blob was the natural fit rather than inventing a flat-key
  scheme for an arbitrary-length list. `PUT /api/settings/litellm-
  endpoints` always replaces the whole set (same full-replace convention
  as the k8s-sandbox settings) and validates each entry (name and base URL
  required, no duplicate names) before writing anything -- a bad entry
  4xxs the whole call rather than partially saving.

  The create/edit-instance form's "LLM provider (LiteLLM)" section gets an
  "Endpoint" dropdown (only shown once at least one is configured) that
  auto-fills the existing Base URL/Models fields -- same auto-fill-then-
  stays-editable convention the Image fields already use for agent
  defaults. There's deliberately no new field on `StoredSpec` recording
  *which* endpoint was picked: `litellmBaseUrl`/`litellmModels` are the
  complete, standalone result once copied, so editing or deleting a saved
  endpoint later never retroactively changes an instance that already
  copied its values.

  This also extended the feature to Claude Code for the first time
  (previously opencode-only, gated by `SupportsOpencodeConfig`/
  `showOpencodeOnly` in the UI) -- following the same "every service
  should reach every agent type" principle as buildkitd/registry/
  k8s-sandbox above. opencode's branch is unchanged (still the generated
  `provider.litellm` block in opencode.json); Claude's branch reads a new
  agent-type-agnostic `litellm` values block directly, setting
  `ANTHROPIC_BASE_URL` (Claude Code's own env var, no config file
  involved) and, from `litellmModels[0]`, `ANTHROPIC_MODEL` -- Claude Code
  has no multi-model provider list the way opencode's config does, so only
  the first configured model means anything to it. The API key env var
  name still differs by agent type (`LITELLM_API_KEY` for opencode vs.
  `ANTHROPIC_API_KEY` for Claude, the same one it already uses to call the
  real Anthropic API directly) -- deliberately not unified, since the
  admin still attaches the matching env credential by hand either way;
  unifying it would have meant either renaming opencode's established env
  var or teaching opencode a second one for no real benefit. Verified live
  against a real cluster, not just rendered chart YAML: saved two test
  endpoints through the API, created a real Claude instance with one's
  values, and confirmed `ANTHROPIC_BASE_URL`/`ANTHROPIC_MODEL` were both
  set correctly from inside the running container before cleaning up.
- **Multi-agent-type support: `agentType` (`opencode` | `claude`), create-
  only.** AgentHive can now provision Claude Code instances
  (`agents/claude/` in this repo -- a from-scratch image, not an upstream
  Anthropic one, built the same way the AgentHive binary itself is)
  alongside opencode ones, through the *same* chart and the *same*
  Provisioner/buildValues code path. The abstraction is deliberately
  small: `internal/instances/agents.go`'s `agentProfiles` registry holds
  just what AgentHive needs to know *before* values reach the chart
  (default image, and whether this type even has an opencode.json-shaped
  config mechanism -- `SupportsOpencodeConfig`, false for Claude, so the
  LiteLLM/opencode.json UI sections hide themselves and `buildValues`
  skips generating a ConfigMap nothing would read). The chart itself
  stays almost entirely agent-agnostic: `agentType` only branches the
  StatefulSet's *main container* (image launch mechanism, mount paths,
  port), in `templates/statefulset.yaml` -- every other template
  (workspace PVC, the pre-install clone Job, buildkitd, codeServer,
  Service/Ingress/HTTPRoute) was already generic enough to need zero
  changes, since they already only depended on the shared `app: opencode`
  pod label and `.Values.image.*`, never on what's actually running
  inside.

  Claude Code has no bundled web server the way opencode does, so its
  "native" port is a terminal instead: the image bakes in `tmux`+`ttyd`,
  and the main container's entrypoint execs `ttyd --writable tmux
  new-session -A -s agent claude` -- `tmux new-session -A` specifically
  so multiple browser tabs/reconnects attach to the *one* live session
  instead of ttyd spawning a fresh `claude` process per connection (ttyd's
  normal behavior, which would otherwise kill/fork the actual working
  session on every reconnect). `ANTHROPIC_API_KEY` reaches it exactly the
  way `LITELLM_API_KEY` already does -- an attached env credential, no
  new secret-handling path. ttyd's own `-c user:pass` flag is wired to
  the same per-instance `serverPassword` already used for opencode's
  basic auth (same thin-guard caveat) -- deliberately not left unauthed
  by default, since a terminal is a materially bigger blast radius than
  opencode's constrained web UI (shell-out risk from most of these CLIs,
  not just "chat with the agent").

  `agentType` is create-only, like `cloneRepo`'s fields -- no
  `UpdateRequest` field exists for it at all. Changing it in place would
  mean swapping the main container's image/launch/mount layout entirely
  under an existing StatefulSet; recreate the instance instead. Verified
  live end to end on a real cluster: default (`agentType` unset/
  `opencode`) confirmed as a pure no-op regression check against the
  already-running `k8s-homelab` instance (untouched, same pod, same age,
  still reachable, after the v0.7.0 rollout); a fresh `agentType: claude`
  instance confirmed with `claude --version` succeeding inside the
  container, and the ttyd terminal page (real `<title>ttyd - Terminal
  </title>`/xterm.js content, not just an HTTP 200) served correctly
  through basic auth over the actual Gateway route. Not yet verified: an
  actual interactive Claude Code session over that terminal (needs a
  real `ANTHROPIC_API_KEY` and a WebSocket-capable client, neither
  available in this environment) and every combination of `agentType:
  claude` with `buildkitEnabled`/`codeServerEnabled`/`cloneRepo` (each
  verified independently against opencode already; not re-verified
  pairwise against Claude).

  Deliberately deferred, not forgotten: the earlier design discussion
  landed on letting *any* agent type -- including opencode -- pick
  "native UI" vs. "terminal" per instance, via a shared, reusable ttyd
  sidecar rather than baking ttyd into each agent's own image. This
  increment ships agent-type-determines-interface instead (opencode is
  always native, Claude is always terminal) -- simpler to ship and verify
  first; the shared-sidecar refactor is the natural next step once a
  third agent type makes the duplication actually annoying. (The
  StatefulSet/Service/Ingress/HTTPRoute objects being literally named
  `opencode` regardless of `agentType` was later fixed by issue #38 --
  see "Per-agent workload names" below.)
- **Settings panel: admin-overridable per-agent-type default image.**
  Picking an agent type in the create form used to leave the Image
  fields blank, forcing you to type the right repository/tag by hand
  every time -- especially inconvenient for Claude, whose image isn't
  something you'd remember off-hand. `internal/instances/
  agent_settings.go`'s `AgentSettingsStore` persists an optional
  repository/tag override per agent type as a ConfigMap
  (`agent-settings`, same "cluster is the database" pattern as
  everything else here -- no new persistence mechanism introduced),
  falling back to `agentProfiles`' own hardcoded defaults for any type
  that's never been customized. The "Settings" button opens a small
  table (one row per known agent type, from `GET /api/agent-defaults`)
  to edit and save overrides; the create form now also fetches that same
  endpoint and auto-fills Repository/Tag the moment you pick an agent
  type (only on create -- an existing instance's fields reflect what
  it's actually running, never silently overwritten just because its
  agentType matches a default). Verified live: saved an override for
  Claude's tag, confirmed `GET /api/agent-defaults` and the underlying
  ConfigMap both reflected it immediately, then created a Claude instance
  with no image specified and confirmed it actually resolved to the
  overridden tag, not the hardcoded one -- not just that the Settings
  panel displayed the right thing.
- **Settings panel: fleet-wide StorageClass for every instance's PVCs.**
  One admin-set `storageClassName` (`AgentSettingsStore.GetStorageClassName`
  /`SetStorageClassName`, same `agent-settings` ConfigMap, a flat key
  rather than per-agent-type) applies to every PVC
  `charts/agenthive-instance` renders -- config/data/workspace,
  code-server-data, buildkitd-cache, registry-data -- across all agent
  types. One class
  for all of them, not configurable per-volume or per-instance, by
  design, for now. The Settings panel's dropdown
  (`GET /api/settings/storage-class`) lists the cluster's real
  StorageClasses (`AgentSettingsStore.ListStorageClasses`, needs a new
  cluster-scoped `storage.k8s.io/storageclasses` get/list RBAC rule) so an
  admin picks from what's actually there rather than typing a name from
  memory; empty means "cluster default," which omits `storageClassName`
  from the rendered PVCs entirely rather than setting it to `""` (a real
  difference -- an explicit empty string means *no* StorageClass on some
  clusters, not "whichever one is marked default"). `StoredSpec.
  StorageClassName` snapshots the setting at Create time rather than
  Provisioner.Update re-resolving it on every call: it ends up on the
  StatefulSet's `volumeClaimTemplates`, which Kubernetes treats as
  immutable after creation (same restriction as `cloneRepo.enabled`/
  `codeServer.enabled` elsewhere in this chart), so changing the
  fleet-wide setting only affects instances created afterward -- an
  existing instance keeps whatever it was created with. Verified via
  `helm template` with and without the value set: the field is correctly
  omitted or rendered on all five PVC sites with no stray blank lines.
- **Embedded terminal: Claude instances open inside the dashboard, no
  separate URL/login needed.** The sidebar's "Agents" entry now lists
  every deployed instance underneath it; clicking one opens its own ttyd
  terminal in an `<iframe>`, right in the main panel, instead of sending
  the admin to a separate public Ingress/HTTPRoute URL. Originally scoped
  to Claude only; `instances.ResolveTerminalTarget` now also routes Codex
  instances the same way (ttyd is its only UI too -- see "Codex CLI as a
  third agent type" below), and opencode instances when their own
  `opencodeTerminal.enabled` toggle is on. Still 400s
  (`instances.ErrNoTerminal`) for a plain opencode instance with that
  toggle off -- opencode's own web UI is a full app, not a terminal, a
  different kind of embed than this one. See "Raw container shell access"
  below for the separate, always-available (no toggle, no agentType
  restriction) way to get a real shell instead of this agent-specific
  terminal.

  `internal/apiserver/terminal.go` reverse-proxies (`httputil.
  ReverseProxy`, which has handled WebSocket upgrades transparently since
  Go 1.12 -- no extra WS library needed) straight to the instance's
  existing `opencode` Service/port 80/ttyd, in its own namespace, and
  injects the `Authorization: Basic ...` header itself from the password
  AgentHive already generated (`instances.ResolveTerminalTarget`) --
  the admin never sees or re-enters ttyd's own basic-auth prompt going
  through this path. No chart change, and no `--base-path` flag on ttyd,
  despite being served from a sub-path (`/api/instances/{name}/terminal/`,
  not `/`): confirmed against a real `ttyd` binary before writing any of
  this that its bundled client computes its token/websocket URLs from the
  *browser's* `window.location.pathname`, not a server-side base-path
  setting, so simply forwarding the request with that prefix stripped
  (ttyd keeps thinking it's served at `/`, same as it always has for the
  existing direct-URL path) is sufficient -- both access paths work
  side by side against the exact same running ttyd process, unmodified.
  Verified live end to end on a real Claude instance, not just locally
  against a bare `ttyd` container: the proxied index page, `/token`
  (returning a real, non-empty token -- proof the injected Basic auth
  actually took effect upstream), and a WebSocket upgrade all succeeded
  through the proxy with zero client-supplied credentials, while a direct
  unauthenticated request to the same Service still correctly 401'd,
  confirming the proxy adds convenience without weakening ttyd's own
  guard. One red herring during that verification: the very first proxied
  request 502'd with "no route to host" -- not a NetworkPolicy or RBAC
  gap (a throwaway pod in the same namespace reached the same Service
  fine at that exact moment), just the Service's endpoint not having
  fully converged in the few seconds right after the pod turned
  `Running`; retried moments later and it worked, so no fix was needed,
  just patience baked into how this was tested.

  On the frontend, the instance list moved from `AgentsPage`'s own fetch
  up into `App.jsx` (now the single source of truth passed down to both
  the sidebar's nav list and the Agents table), since two places
  independently polling the same list risked the sidebar and the table
  disagreeing right after a create/delete. The terminal view also skips
  the dashboard's usual centered-column layout -- an iframe'd terminal
  should fill the space it's given, not sit in a narrow reading column.

- **Agent pods can run the unmodified upstream vendor image
  (`ghcr.io/anomalyco/opencode`, plain `node:22-alpine`) instead of a
  custom-built wrapper, with missing tools (kubectl, helm, git, the
  `claude` CLI itself, ...) supplied by an init container instead of a
  Dockerfile.** Kubernetes Image Volumes (`spec.volumes[].image`, KEP-4639)
  are the cleaner mechanism for this -- mount an OCI image as a volume,
  no copy step -- but need kubelet support that genuinely differs across
  this repo's own clusters: the original cluster this feature was first
  tried against didn't have it (confirmed empirically -- the field got
  silently stripped on admission, pod came up fine, mount just never
  existed), so this shipped as a plain init container copying into a
  shared `emptyDir` instead, which needs nothing special and works on
  any cluster. A newer cluster (k8s-03, 1.37) turned out to support
  Image Volume for real, confirmed the same way (a real pod, not a
  version-number guess) -- see "Per-instance agent-tools delivery mode"
  further down for how that got added as a per-instance opt-in
  (`toolsDeliveryMode`) rather than replacing the copy-based default
  outright, since "image-volume" still fails outright on a cluster
  without the support.

  `agents/agent-tools/Dockerfile` builds the shared toolbox, two different
  ways depending on what each tool actually needs: statically-linked Go
  binaries (`kubectl`, `helm`, `crane`, `buildctl`) are plain file copies
  with zero runtime dependency on whatever they end up mounted into;
  everything apk-installed (`git`, `curl`, `bash`, `jq`, `python3`,
  `tini`, `su-exec`, `shadow`, `tmux`, `ttyd`, ...) is installed into an
  *alternate apk root* (`apk --root`) so the whole shared-library
  dependency closure comes along, safe only because the vendor images are
  confirmed to be the same Alpine 3.24.x branch (same musl ABI). The
  `claude` CLI itself is npm-installed in a `node:22-alpine` build stage
  specifically (not this image's own Alpine base) so its ABI matches the
  actual vendor runtime it's copied into. One real gap found this way:
  git's HTTPS remote helper lives outside its normal exec-path lookup,
  needing `GIT_EXEC_PATH` set explicitly, or `git clone https://...` fails
  with "remote helper 'https' aborted" -- caught by actually running a
  real clone through the injected toolbox, not just checking `--version`.

  `templates/statefulset.yaml`'s new `agent-tools-copy` initContainer
  populates a shared `emptyDir` from `toolsImage` before the main
  container starts; the main container mounts it read-only and gets it
  onto `PATH`/`LD_LIBRARY_PATH`/`GIT_EXEC_PATH` via pod env (everything
  that used to be a Dockerfile `ENV` line, moved to values that don't need
  a rebuild to change). The vendor images' own ENTRYPOINT knows nothing
  about the chown-then-drop-privileges dance the old custom images baked
  in, so `command` now points at an injected `tini` running an entrypoint
  script delivered via a ConfigMap (`files/opencode-entrypoint.sh`,
  `files/claude-entrypoint.sh`) instead of something `COPY`'d into an
  image -- same root-then-`su-exec` shape as before, except the user/group
  now gets *created* fresh every boot (`addgroup`/`adduser`) rather than
  renumbered, since the vendor image's filesystem is pristine on every
  pod start and the user never pre-exists. One real gotcha caught live:
  `node:22-alpine` already ships a `node` user/group at uid/gid 1000, so
  creating `claude` at the same ids collided (`adduser: unknown group
  claude`, because `addgroup` had silently failed) until the entrypoint
  also ran `deluser node`/`delgroup node` first -- the exact fix the old
  custom image already had baked in at build time, just moved to boot time.

  Both the fleet-wide default (Settings panel: "Agent tools image" tile)
  and a per-instance override (create/edit dialog's "Agent tools image"
  fieldset, next to the main "Image" one) are wired the same way the main
  per-agent-type image already was -- `AgentSettingsStore.GetToolsImage`/
  `SetToolsImage`, a flat global key pair in the same `agent-settings`
  ConfigMap (not per-agentType, since both types share one toolbox),
  `GET`/`PUT /api/settings/tools-image`, and `ToolsImageRepository`/
  `ToolsImageTag` on `CreateRequest`/`UpdateRequest`/`StoredSpec` mirroring
  `ImageRepository`/`ImageTag` exactly. Changing the fleet-wide default
  takes effect on the next instance created, with no AgentHive
  redeploy needed -- used during this feature's own live testing to patch
  a broken first build of the tools image (`FROM scratch` has no `sh`,
  so the init container's own copy command couldn't run) without a second
  AgentHive rebuild/rollout.

  Verified live end to end against the real cluster for both agent types,
  using the raw vendor images with no overrides beyond pointing
  `imageRepository`/`imageTag` at them: a real opencode instance on
  `ghcr.io/anomalyco/opencode` came up with PID 1 as the injected `tini`,
  the `opencode` process running as uid 1000 (confirmed via `ps`, not just
  assumed), `kubectl version --client` and a real `git clone` over HTTPS
  both working, and the opencode web server itself answering (401 without
  credentials, 200 with the real generated password -- not just "process
  didn't crash"); a real Claude instance on plain `node:22-alpine` came up
  the same way, `claude --version` reporting a real version, and `ttyd`
  listening with the injected Basic-auth credential wired in. The old
  custom-built images (`agents/claude/Dockerfile`, the separate
  `opencode-docker` repo's `Dockerfile`) still exist and still work if
  pointed at deliberately -- nothing in the chart requires the vendor
  image specifically. Both `agents.go`'s hardcoded `AgentProfile` defaults
  and this chart's own `values.yaml` default now point at the vendor
  images (`ghcr.io/anomalyco/opencode`, `node:22-alpine`) -- confirmed live
  with a zero-override instance creation after clearing a pre-existing
  Settings override that was shadowing the new Go defaults (the
  `agent-settings` ConfigMap's saved values always win over the hardcoded
  ones, by design -- see `AgentSettingsStore.Get`).

- **Optional ttyd terminal for opencode too, toggleable per instance
  (`opencodeTerminal.enabled`).** Claude's branch has always exposed a
  ttyd+tmux terminal as its *only* UI, since Claude Code has no bundled
  web server. opencode already has its own native web UI, but the exact
  same ttyd/tmux binaries are sitting in the `agent-tools` toolbox either
  way (both agent types get the identical init-container copy) -- so
  adding a terminal for opencode too needed no new image, no second
  container, nothing beyond wiring up a background process. When
  `opencodeTerminal.enabled` is set, `opencode-entrypoint.sh` backgrounds
  `ttyd --writable -p 7681 ... tmux new-session -A -s agent opencode`
  (the bare TUI, not `opencode web`) before `exec`ing into the actual web
  server -- backgrounded, not another `exec`, specifically so the web
  server stays this script's real foreground process and the chart's
  existing readiness/liveness probes (TCP-only, checking the `http` port)
  keep meaning exactly what they always have. The orphaned ttyd ends up
  reparented to `tini` (PID 1) on the final `exec`, which reaps it like
  any other child -- the same reason `tini` was already in the picture.
  Exposed via a dedicated `opencode-terminal` Service/Ingress/HTTPRoute
  (own hostname, same split as `codeServerIngress`/`codeServerHttpRoute`),
  not a second port on the main Service, since a raw interactive terminal
  is a materially bigger blast radius than opencode's own web UI and is
  worth being able to turn on/off or restrict independently. Reuses the
  instance's existing `TTYD_CREDENTIAL` (same password as the main UI) --
  no separate password field, unlike code-server's own. The chart fails
  to render (rather than silently no-op) if this is set for
  `agentType: claude`, which already runs its terminal unconditionally as
  the pod's only UI; AgentHive's `Provisioner.Create`/`Update` reject
  the same combination before Helm is even invoked, for a cleaner API
  error. Verified live: a real opencode instance with this enabled came
  up with both `opencode web --port 4096` (uid 1000) and
  `ttyd ... tmux new-session -A -s agent opencode` (same uid) running
  side by side, both Services independently reachable, each enforcing
  its own Basic-auth credential correctly (401 without, 200 with) --
  confirming the two UIs genuinely coexist rather than one clobbering the
  other.
- **Per-instance agent-tools delivery mode: init-container copy, or
  Kubernetes' native Image Volume.** `StoredSpec.ToolsDeliveryMode`
  ("copy", the default, or "image-volume"), a dropdown next to the
  Agent-tools-image fields in the create/edit form. "copy" is the
  original mechanism (see Architecture above): an agent-tools-copy
  initContainer `cp -a`s the toolsImage's filesystem into a plain
  emptyDir. "image-volume" instead mounts toolsImage directly via
  `spec.volumes[].image` (stable since Kubernetes 1.33) -- no init
  container, no copy step, the kubelet mounts the image's layers
  read-only in place. This was tried once before and abandoned (see the
  comment history on templates/statefulset.yaml) when it was confirmed
  unavailable on this repo's then-current cluster; revisited after a
  newer cluster (k8s-03) turned out to support it, confirmed empirically
  with a real pod before building anything (not from version-number
  assumptions) -- Image Volume support genuinely differs between this
  repo's own clusters, which is why this is a per-instance opt-in rather
  than always preferring the newer mechanism: naming "image-volume" on a
  cluster without it fails at pod admission, the same way an unsupported
  RuntimeClassName would.

  Implementation-wise, both templates/statefulset.yaml and
  templates/task-job.yaml compute `$toolsMount`/`$toolsBin`/`$toolsRoot`
  Helm vars once at the top of the file and use them everywhere a path
  under the agent-tools mount was previously hardcoded (PATH,
  LD_LIBRARY_PATH, GIT_EXEC_PATH, tini's own command path, the
  volumeMount itself) -- needed because the two modes produce genuinely
  different directory shapes: "copy" merges toolsImage's `/opt/agent-
  tools` and `/opt/agent-tools-root` into one mounted tree (the emptyDir
  root, with the apk-root's contents nested under a `root/` subdirectory
  of it), while "image-volume" mounts the WHOLE image rootfs at one
  path, where `/opt/agent-tools` and `/opt/agent-tools-root` are
  siblings, exactly as they are inside the image -- confirmed via a real
  pod exec before writing a single template line, not assumed from the
  Dockerfile alone.

  Verified live end to end against k8s-03 for both opencode and Claude
  Code: `toolsDeliveryMode: image-volume` reached Running with zero
  initContainers and the `agent-tools` volume genuinely typed `image`
  (not `emptyDir`) on the real pod spec; `kubectl exec` confirmed
  `kubectl`/`helm`/`crane`/`buildctl`/`git` (opencode) and
  `claude`/`tmux`/`ttyd`/`tini` (Claude Code, PID 1 -- ttyd's own log
  showed it actually listening) all resolve correctly through the
  rewritten PATH/GIT_EXEC_PATH, and confirmed `toolsDeliveryMode: copy`
  (the default, omitted entirely) still works unchanged -- a deliberate
  regression check, not assumed safe just because the diff looked
  mechanical.
- **Per-instance RuntimeClass, for sandboxed container runtimes (gVisor,
  Kata Containers).** `StoredSpec.RuntimeClassName`, surfaced as a
  dropdown in the create/edit-instance form, populated live from
  `AgentSettingsStore.ListRuntimeClasses` (`GET /api/runtime-classes`, a
  cluster-scoped `node.k8s.io/v1` RuntimeClass list) rather than requiring
  an admin to type a name from memory. Empty (the default) omits
  `runtimeClassName` from the pod spec entirely, i.e. whatever the
  cluster's own default container runtime is (normally runc). Unlike
  StorageClassName, this is a plain pod spec field, not baked into any
  StatefulSet volumeClaimTemplate, so it's safe to change on an existing
  instance -- Update just rolls the pod. Applies to both the StatefulSet
  (persistent mode) and the task Job (`mode: task`).
  Verified live against a real cluster with both gVisor and Kata
  Containers configured: `kata-qemu` worked end to end (create → Running,
  pod's `spec.runtimeClassName` confirmed set). `gvisor` initially did
  NOT -- `agent-tools-copy`'s `cp -a /opt/agent-tools-root/. ...` (see
  templates/statefulset.yaml) failed with `Operation not permitted`
  copying `/dev/null`/`/dev/urandom`/etc., because gVisor's sandboxed
  kernel (`runsc`) blocks device-node creation the way a real kernel
  (Kata's own VM, or plain runc) doesn't. Root cause: `apk --initdb`
  (agents/agent-tools/Dockerfile's alternate-root install) pulls those
  device nodes in as part of alpine-baselayout's normal minimal-root
  skeleton, but nothing this image's tools actually do ever reads them --
  every pod already has its own real `/dev` from the container runtime
  regardless of what's copied into it. Fixed by deleting
  `/opt/agent-tools-root/dev` at image build time (`agent-tools:v0.1.3`)
  instead of special-casing the copy command or shipping a second,
  gVisor-specific image -- one image now works under every runtime.
  Verified live end to end post-fix: a real opencode instance with
  `runtimeClassName: gvisor` reached Running, `git`/`/dev/null` both
  confirmed working via `kubectl exec` inside the sandboxed container.
- **Settings: fleet-wide default domain, suggested into the create form.**
  One admin-set `domain` (`AgentSettingsStore.GetDomain`/`SetDomain`, same
  `agent-settings` ConfigMap, a flat key) drives a pure client-side
  suggestion in the create dialog: `<instance-name>-ui.<domain>` for
  opencode's own web UI, `<instance-name>-tui.<domain>` for anything
  whose only UI is a terminal (Claude, Codex, or opencode with its own
  terminal toggle on). Never read by `Provisioner` and never affects a
  deployed instance -- purely a "suggest once, then defer to whatever the
  admin actually typed" convenience, the same contract the Image fields'
  auto-fill already has, just driven by a continuously-typed field (the
  instance name) instead of a one-shot selection.
- **Settings: Routing -- HTTPRoute vs Ingress for every agent URL (#19).**
  One fleet-wide `RoutingSettings` (`global.routing` JSON key in the same
  `agent-settings` ConfigMap; `GET/PUT /api/settings/routing`) picks the
  route type for the main UI and every capability host (code-server,
  browser, opencode terminal), plus Gateway `parentRefs` (HTTPRoute) or
  `ingressClassName` (Ingress), plus extra labels/annotations on every
  route. All route values go through one helper
  (`internal/instances/routing.go`'s `routeValues.apply`), which always
  sets both the Ingress and HTTPRoute keys explicitly, so a new capability
  can't skip the setting. Ingress annotations merge with the chart
  defaults (cert-manager issuer, nginx timeouts), and a key you set
  overrides that default. Validated on save (e.g. HTTPRoute with no
  parentRefs is a 400). With nothing saved, `ProvisionerConfig.
  GatewayParentRefs` still applies, so upgrades don't change existing
  deployments. A saved change reaches an existing instance on its next
  Update, which swaps HTTPRoutes for Ingresses (or back) cleanly.
  Verified live on k8s-03 in both modes, including swaps in both directions.
- **Create is non-blocking.** A real `Create` (namespace + quota +
  NetworkPolicy + Secrets + Helm install) genuinely takes ~10-15s against
  a real cluster; the dialog used to just sit on "Creating…" for that
  whole stretch, which read as stuck rather than busy. It now closes
  immediately and hands the request off to `App.jsx`, which shows an
  optimistic "Provisioning" row in the Agents table (never sent to the
  backend, purely client-side, replaced by the real instance -- or
  removed, with an error banner -- once the request actually resolves)
  and keeps the sidebar's own instance list on the authoritative fetch
  only, so a not-yet-real instance never gets a dead terminal-nav link.
  `Update` (editing an existing instance) deliberately stayed fully
  blocking: there's no "appears in the list" moment to decouple from, and
  an admin editing something already visible is usually waiting
  specifically to see whether the save took.
- **Copy an instance's password from the UI.** `Provisioner.GetPasswords`
  reads the already-generated `OPENCODE_SERVER_PASSWORD`/code-server
  password Secrets back out and returns them over `GET
  /api/instances/{name}/password` -- the one deliberate exception to "a
  password never round-trips back out of AgentHive's own storage"
  (see "Secret material never round-trips..." above), justified because
  an admin who can already create/edit/delete the instance can already
  derive the same value with `kubectl get secret`; this just saves the
  trip. Only ever fetched on click (never preloaded for the whole table)
  via a "Copy password" button per row.
- **`litellmSetDefault`: make the configured LiteLLM model opencode's
  actual starting model, not just an available one (create-only).** Until
  this, `litellmBaseUrl`/`litellmModels` made the provider *available* in
  opencode.json, but a brand-new session still started on whatever
  opencode's own default was -- the admin had to pick the LiteLLM model
  by hand at least once. The checkbox sets opencode.json's top-level
  `model` key to `litellm/<first configured model>` in
  `buildOpencodeConfigJSON`, opencode's own mechanism for which
  provider/model a session actually starts with. Create-only by product
  decision (there's no `UpdateRequest` field for it at all, unlike most
  other toggles here) -- same reasoning as `agentType`/`cloneRepo`: once
  the instance exists, there's no later request that could make this
  retroactively change what a session already started with.
- **Capability registry: optional add-ons (buildkitd, the bundled
  registry, the k8s sandbox, code-server, opencode's own terminal toggle)
  unified behind one `Capability` interface + registry
  (`internal/instances/capabilities.go`), mirroring `agents.go`'s own
  `agentProfiles` registry.** Each of the five used to be wired by hand,
  separately, through `CreateRequest`/`UpdateRequest`/`buildValues`/
  validation -- adding a sixth meant touching all of those call sites
  again. Each capability now owns its own `ApplyValues` (its slice of the
  Helm values map) and `Validate` (any agentType-compatibility rule,
  e.g. opencode's terminal toggle being rejected for every other agent
  type) behind one shared loop; two small optional interfaces
  (`SkillProvider`, `NamespacePrivilegeRequirer`) cover the two
  capabilities that need more than that (a skill doc; buildkit's
  namespace-PSS escalation) without forcing every capability to implement
  methods it doesn't need. `k8sSandboxEnabled`'s genuinely bespoke
  namespace/RBAC lifecycle (create-time-only naming, idempotent re-apply,
  rollback-on-failure) deliberately stayed outside this abstraction --
  forcing it in would have meant a leaky lowest-common-denominator shape
  for the one capability that's actually unlike the other four.

  The chart side of the same problem (three byte-identical
  `*-skill-configmap.yaml` template files, one per skill-bearing
  capability, each needing its own volume/volumeMount block duplicated
  across *both* agent branches in `statefulset.yaml`) collapsed into one
  `templates/skill-configmaps.yaml` plus one `range $name, $skill :=
  .Values.skills` loop per mount site. Adding a seventh skill-bearing
  capability with no new sidecar now needs zero new template files -- just
  one `skills.<name>` entry in `values.yaml` and one new `Capability`
  struct; a capability that *does* need a new sidecar (a brand-new
  daemon, not just an env var + skill doc) still needs its own
  Deployment/Service template, same as buildkitd/the registry today --
  that part is inherent, not boilerplate this refactor was trying to
  remove. Verified by creating a real instance with all three
  skill-bearing capabilities enabled at once and confirming all three
  `SKILL.md` files landed at the right paths with the right content, the
  sandbox namespace/RBAC and the two sidecars all still provisioned
  correctly, and that deleting the instance tore the sandbox namespace
  down too -- not just that the chart rendered.
- **Task mode: an instance that runs a given instruction once, to
  completion, instead of forever.** `mode: "task"` (`CreateRequest`/
  `StoredSpec`, create-only) swaps the always-on StatefulSet for a
  one-shot `batch/v1` Job (`templates/task-job.yaml`,
  `backoffLimit: 0` -- same "a failure here is deterministic, retrying
  just delays the real error" reasoning the pre-install clone Job already
  uses) that invokes the agent's own non-interactive CLI form instead of
  its server/TUI form: `opencode run "<instructions>" --auto`, `claude -p
  "<instructions>" --dangerously-skip-permissions`. Both flags exist
  specifically for "no human in the loop, already sandboxed" use --
  confirmed against each CLI's own `--help`/docs before relying on them,
  not guessed. `codeServerEnabled`/`opencodeTerminalEnabled`/
  `ingressHost` are rejected outright alongside `mode: "task"` -- none of
  them mean anything for a Job with no human ever looking at it. The
  `workspace` PVC (and `cloneRepo`, unchanged) work the same way
  regardless of mode; `config`/`data` become plain `emptyDir`s instead of
  PVCs for a task, since there's no "next session" of the same instance
  to persist a cache for.

  Watching a Job to completion needed something no HTTP request is still
  around to do -- `TaskWatcher` (`internal/instances/taskwatcher.go`) is
  AgentHive's first background loop ever (everything else is still
  purely request-driven: a handler calls a `Provisioner` method, which
  runs synchronously and returns). A plain 30-second poll, not an
  informer/watch and not a CRD/controller-runtime reconciler -- the
  earlier architecture discussion this came out of concluded
  reconciliation was needed, but not a full operator, for an admin-driven
  tool at this scale. On each tick it lists every instance still recorded
  `Running`, checks its Job, and on a terminal state captures the task
  pod's log (size-capped, truncated to the most recent 64KB) and persists
  `TaskStatus`/`TaskOutput`/`TaskCompletedAt` back to the Store -- the one
  deliberate exception to "`StoredSpec` is pure admin-set desired state,
  `Phase` is always computed live, never stored": a Job's logs are an
  ephemeral resource that's gone once its pod/namespace is cleaned up, so
  the *result* has to be captured once and kept, unlike everything else
  `computeStatus` can just recompute on demand. New `Succeeded`/`Failed`
  phases; granting `pods`/`pods/log` RBAC to read them closes this
  project's own previously-listed "no log viewer" gap, for task-mode
  instances specifically. The dashboard's "New instance" dialog gained a
  Mode toggle (hiding the now-meaningless Exposure/code-server/terminal
  sections when task is picked) and a "View output" page per task
  instance; `InstanceDialog`'s create-only task-instructions field and
  the table's phase badge both ride the same mechanisms every other
  create-only/computed field already uses.

  A real failure caught a real bug in `Create`'s own error handling, not
  just task mode's: a k8s-sandbox-enabled instance whose Helm install
  later failed (a bad clone URL, in this case) left its sandbox namespace
  behind with no Store record to ever notice it again -- `Delete`'s own
  sandbox teardown is keyed off a Store record, which `Create` hadn't
  written yet at the point of failure. Confirmed the hard way: exactly
  this orphaned `<name>-sandbox`, which then blocked every retry of the
  same instance name with "a namespace with that name already exists."
  Fixed with a `defer`-based rollback in `Create` -- roll back the
  sandbox namespace it just created if anything after that point fails,
  not just leave it. Verified live end to end for both agent types,
  success and failure paths both: a real opencode task correctly
  discovered `/workspace` was the only writable location (after two
  failed attempts elsewhere) and reported `Succeeded` with the real
  transcript captured; a real Claude task deliberately pointed at the
  wrong credential name correctly reported `Failed` with the real auth
  error captured, not a stuck `Running` state.
- **Codex CLI as a third agent type -- added specifically to pressure-test
  whether the abstractions above actually generalize, not because two
  agents happened to make them look clean.** `agents.go` needed exactly
  the "one entry here, one chart branch" its own doc comment already
  promised: `AgentCodex`, `node:22-alpine` (same reasoning as Claude --
  no vendor image of its own either), npm-installed into `toolsImage`
  (`agents/agent-tools/Dockerfile`'s `fetch-codex-cli` stage, identical
  shape to Claude's own `fetch-claude-cli`). `codex exec "<instructions>"
  --dangerously-bypass-approvals-and-sandbox` confirmed task mode's
  one-shot-invocation assumption genuinely generalizes -- the real,
  documented non-interactive flag, found by reading Codex's own docs, not
  assumed from the other two agents' shape. Persistent mode wraps bare
  `codex` in the same ttyd+tmux pattern Claude's branch already
  established (no native web UI either way).

  Doing this for real, not hypothetically, surfaced four latent bugs the
  first two agent types had been quietly hiding by only ever excluding
  "claude" by name instead of actually meaning "not opencode": the
  opencode-terminal fail-guard and render-guard (both chart-side and in
  `capabilities.go`'s `Validate`), the embedded-terminal proxy's service
  routing (`ResolveTerminalTarget`), and the create dialog's `-ui`/`-tui`
  hostname suggestion all had to be fixed to check the right condition.
  Each would have quietly misbehaved for Codex -- a dangling Service
  pointing at a port that doesn't exist, a 400 where a working terminal
  should be, a suggested hostname implying a web UI that was never going
  to exist -- exactly the kind of gap a true third data point catches
  that two never will.

  LiteLLM integration turned out to be the one place the existing
  two-mechanism split (opencode's generated JSON config, Claude's plain
  env vars) had no obvious third slot: Codex needs its own generated
  `~/.codex/config.toml` (`internal/instances/codex_config.go`,
  `buildCodexConfigTOML`, `AgentProfile.SupportsCodexConfig` -- a
  deliberately separate mechanism, not forced to share opencode's). Two
  things about it only verification against a real endpoint caught,
  not documentation: `wire_api = "chat"` (an older third-party guide's
  advice) is flatly rejected by the installed Codex version
  ("no longer supported"); `wire_api = "responses"` is the only accepted
  value, confirmed correct by also curling the same LiteLLM `/v1/responses`
  endpoint directly (a real `200`, a real completion) -- but `codex exec`
  itself still consistently hit a real `429` from the same endpoint for
  the specific model alias in use on this cluster, an external rate-limit/
  capacity issue between Codex's own request pattern and that LiteLLM
  deployment, not a bug in the generated config. Left as `wire_api =
  "responses"` (the only correct value) with generous
  `stream_idle_timeout_ms`/`stream_max_retries` added so a real failure
  surfaces as a clean "exceeded retry limit, last status: 429" instead of
  an opaque reconnect loop -- documented here rather than silently
  reverted, since the mechanism is confirmed correct and the failure mode
  is outside this project's control either way.
- **Raw container shell access -- a real `sh` inside an instance's
  container, from the dashboard, independent of whichever agent is
  running.** Deliberately not a second ttyd process baked into the chart
  (which would mean another always-on exposed port per instance, guarded
  by nothing stronger than the same thin Basic-auth already flagged
  elsewhere in this document) -- AgentHive's own backend acts as its
  own `kubectl exec` client instead (`Provisioner.Exec`,
  `internal/instances/shell.go`, `remotecommand.NewSPDYExecutor` against
  the Kubernetes API's `pods/exec` subresource directly), bridged to the
  browser over a plain WebSocket (`internal/apiserver/shell.go`,
  `gorilla/websocket` -- the first WebSocket library and the first
  terminal-emulation frontend library (`@xterm/xterm` + `@xterm/
  addon-fit`) either one this project has needed; the existing embedded
  ttyd terminal is a plain iframe pointed at a reverse proxy and never
  touches either). No chart change at all was needed -- container names
  are already fixed and known per branch (`opencode`, `agent` for
  Claude/Codex, `task` for any agentType's task-job.yaml), so picking the
  right one is a Go-side lookup table, not new chart surface.
  `ResolveShellTarget` confirms the target pod/container is actually
  Running before ever upgrading the connection, so a finished task
  instance's shell attempt 400s with a clear message instead of a raw
  Kubernetes API error. The shell starts `cd`'d into `/workspace` when
  that path exists, landing the admin somewhere immediately useful
  instead of an empty `/`. Verified live: real commands against both
  container-name branches, a mid-session browser resize confirmed to
  actually resize the remote PTY (`stty size` matching exactly, not just
  the initial size), and both error paths (nonexistent instance, finished
  task) returning the clean error instead of a raw 500 or a hung socket.

  **The shell runs as the container's own default (root) user, not the
  non-root user the agent itself runs as.** `kubectl exec`-style access
  bypasses the image's `ENTRYPOINT` entirely -- it starts a brand-new
  process directly in the container, so none of `opencode-entrypoint.sh`'s/
  `claude-entrypoint.sh`'s/`codex-entrypoint.sh`'s own chown-then-`su-exec`-
  down dance runs for it. This is standard Kubernetes behavior for any pod
  shaped this way, not specific to this feature, but it's a materially
  wider blast radius than the agent process itself ever gets, so the
  dashboard's shell page says so directly rather than leaving an admin to
  assume shell access matches the agent's own restricted permissions.
- **"Access files" on a saved config (issue #25)** -- the same exec
  WebSocket bridge (`serveExecWebSocket`), pointed at a short-lived
  helper pod instead of an instance. A saved config is a tarball on
  AgentHive's own RWO PVC, not a volume another pod can mount, so
  `internal/instances/configeditor.go` streams it into a
  `config-editor-<name>` pod in AgentHive's own namespace (tools image,
  uid 1000, no service-account token, no capabilities, a deny-all
  `NetworkPolicy`, `activeDeadlineSeconds` 1h), extracted into an
  `emptyDir`. **Save changes** re-tars it over the same saved config
  (`SavedConfigStore.Overwrite`); **Save as…** writes a new one;
  **Discard** just deletes the pod. One session per saved config: opening
  it again reattaches; Delete returns 409 while one is open; a session
  with no terminal attached for 5 minutes is reaped, and AgentHive deletes
  leftover editor pods on startup. vim/less come from agent-tools'
  apk root (v0.1.4+), with `TERMINFO_DIRS`/`VIMRUNTIME` pointed at the
  prefixed paths. No endpoint returns file contents -- the terminal is the
  only way in, since these tarballs hold login tokens.
- **Per-agent workload names (issue #38)** -- an instance's agent
  workload is named `<agentType>-<NN>` (`opencode-01`, `claude-01`,
  `codex-01`) instead of always `opencode`: the StatefulSet (so pod
  `claude-01-0`, PVCs `config-claude-01-0`/`data-claude-01-0`), its
  Service, Ingress/HTTPRoute, `<name>-server-auth` Secret, `app` label
  and NetworkPolicy selector, `<name>-terminal` for opencode's optional
  terminal, and `<name>-task` for a task-mode Job. One helper each side
  -- the chart's `agenthive-instance.agentName` (`_helpers.tpl`, from
  `agentInstance.index`) and Go's `agentWorkloadName`
  (`internal/instances/workload.go`) -- with the index as a parameter, so
  a future multi-agent hive can render `-02`, `-03` side by side. Go
  resolves the name once at Create, stores it as `StoredSpec.WorkloadName`
  and always passes it to the chart explicitly (`agentInstance.name`).
  Instances created before this have no `WorkloadName` and keep the old
  `opencode`/`opencode-server-auth`/`task-run` names: StatefulSet names
  and the PVC names derived from them are immutable, and renaming would
  orphan their config/data volumes. Container names (`opencode`/`agent`/
  `task`) are unchanged.

## UI

`web/` is a React + Vite + Tailwind app, styled in the shadcn/ui convention
(hand-authored components over Radix UI primitives, under
`web/src/components/ui/` -- not the shadcn CLI, which needs an interactive
init flow this repo doesn't use). It calls the plain JSON `/api/*` endpoints
below, plus one WebSocket endpoint (`/api/instances/{name}/shell`, see "Raw
container shell access" above) rendered with `@xterm/xterm` +
`@xterm/addon-fit` -- the only two frontend dependencies here that aren't
either React/Vite/Tailwind plumbing or a Radix primitive. `Dockerfile`
builds it in its own Node stage and copies the built `dist/` into the final
image; there's nothing to install/build locally unless you're running
outside Docker (see "Running locally").

(An earlier vanilla-JS/no-build version, and an htmx+Alpine.js/server-rendered-HTML
prototype, were both built and deployed for side-by-side comparison before
settling on this one -- removed once the React version was picked, nothing
left to maintain from either.)

## Repo layout

```
cmd/agenthive/        main() -- wires everything together
internal/apiserver/       REST API + static file serving
internal/instances/       domain logic: Provisioner, Store, validation
internal/helmutil/        Helm SDK wrapper (install/upgrade/uninstall)
internal/k8sutil/         Kubernetes client construction
web/                      admin UI -- React + Vite + Tailwind + Radix ("shadcn/ui"-style), built to web/dist and served at "/"
charts/agenthive-instance/ the per-tenant chart AgentHive installs
charts/agenthive/     the chart that deploys AgentHive itself
agents/agent-tools/       shared toolbox image (kubectl/helm/git/the Claude+Codex CLIs/tini/su-exec/...) copied into every instance by an init container
agents/claude/            legacy, from-scratch Claude Code agent image -- still works if pointed at deliberately, superseded by agent-tools + the vendor node:22-alpine image
Dockerfile                builds the AgentHive image
```

## Running locally

Build the UI once (needs Node; or run the equivalent inside a `node:20-alpine`
container if you don't have Node locally, same as `Dockerfile`'s build stage
does):

```sh
cd web && npm install && npm run build && cd ..
```

Then, against whatever cluster your kubeconfig currently points at:

```sh
go run ./cmd/agenthive
```

This binds `:8080`, reads `web/dist` from the repo for the UI (`WEB_DIR` env
var if you want to point elsewhere), and uses an `AGENTHIVE_NAMESPACE` of
`agenthive` for its own store (create that namespace first, or
point it at one you already have access to:
`AGENTHIVE_NAMESPACE=default go run ./cmd/agenthive`).

Iterating on the UI itself is faster with Vite's own dev server
(`cd web && npm run dev`), which proxies `/api/*` to a `go run
./cmd/agenthive` already running on `:8080` -- see `web/vite.config.js`
if you add a proxy block there; it isn't configured yet since this hasn't
come up in practice.

The ServiceAccount your kubeconfig's current context uses needs roughly the
permissions in `charts/agenthive/templates/clusterrole.yaml` -- for a
local dev cluster you fully control, cluster-admin is the path of least
resistance; don't do that against a shared cluster.

## Deploying for real

Prefer a guided install? Point your AI coding agent at
[`agentic-install.md`](agentic-install.md). It asks you a few questions,
generates a `values.yaml`, and installs the chart for you.

1. Build and push both images to a registry your cluster can pull from.
   The chart has no default image, so you supply both:
   ```sh
   docker buildx build --platform linux/amd64 -t <registry>/agenthive:<tag> --push .
   docker buildx build --platform linux/amd64 -t <registry>/agent-tools:<tag> --push agents/agent-tools
   ```
2. Install AgentHive itself. The `charts/agenthive/values.yaml` comments
   document every option. Via classic Ingress:
   ```sh
   helm install agenthive charts/agenthive \
     -n agenthive --create-namespace \
     --set image.repository=<registry>/agenthive --set image.tag=<tag> \
     --set instanceDefaults.toolsImage.repository=<registry>/agent-tools \
     --set instanceDefaults.toolsImage.tag=<tag> \
     --set ingress.enabled=true --set ingress.host=<your-host> \
     --set ingress.className=<ingress-class>
   ```
   ...or via Gateway API `HTTPRoute`:
   ```sh
   helm install agenthive charts/agenthive \
     -n agenthive --create-namespace \
     --set image.repository=<registry>/agenthive --set image.tag=<tag> \
     --set instanceDefaults.toolsImage.repository=<registry>/agent-tools \
     --set instanceDefaults.toolsImage.tag=<tag> \
     --set httpRoute.enabled=true --set httpRoute.host=<your-host> \
     --set httpRoute.parentRefs[0].name=<your-gateway> \
     --set httpRoute.parentRefs[0].namespace=<gateway-namespace> \
     --set httpRoute.parentRefs[0].sectionName=<https-listener-name>
   ```
   Both `ingress` and `httpRoute` accept `labels` and `annotations`.
   `instanceDefaults.gatewayParentRefs` sets the Gateway that agent
   instances' own HTTPRoutes attach to. Leave it empty and agent instances
   use Ingress. Settings -> Routing in the UI overrides it.
3. Create an instance from the UI (or `POST /api/instances`). AgentHive
   creates the target namespace, applies a
   `ResourceQuota`/`LimitRange`/default-deny `NetworkPolicy`, writes any
   SSH/env secrets, and installs `charts/agenthive-instance` into it as a
   Helm release named after the instance.

### Gateway API and the default NetworkPolicy

The default `allow-exposed-ports` NetworkPolicy (see
`internal/instances/namespace.go`) was specifically verified against a
Cilium Gateway: an earlier version scoped the allow-rule to a `NamespaceSelector`
matching an `ingress-nginx` namespace (a reasonable default for a classic
ingress-nginx setup, but Cilium's Gateway API traffic is terminated
by Cilium itself, not routed through a pod in some separate, selectable
namespace) -- that would have left every exposed instance's port
unreachable despite its HTTPRoute showing `Accepted`. Caught and fixed by
actually creating a test instance with both the main UI and a code-server
sidecar exposed and `curl`ing both hostnames end to end (401/302,
respectively -- both real responses from the app, not a connection
timeout) before trusting it.

Full create → provision → Running → shared-workspace write (confirmed
bidirectionally between the opencode and code-server containers) → delete
→ namespace gone cycle was verified end to end against that cluster.

## Security notes -- read before exposing this beyond your own workstation

- **AgentHive has no authentication of its own.** Whoever can reach its
  UI/API can create SSH deploy keys and API-token secrets in any namespace
  it provisions, and see which instances exist. Put a real authenticating
  proxy in front (oauth2-proxy, Cloudflare Access, Tailscale, your SSO's
  forward-auth) before exposing it past a private network -- this is called
  out again in `charts/agenthive/values.yaml`.
- **opencode's own basic auth (`serverPassword`) is a thin guard**, inherited
  from the original opencode-docker chart's own assessment of it -- fine
  behind a VPN, not a substitute for a real auth layer on anything
  internet-reachable.
- **AgentHive's ServiceAccount is powerful.** It needs cluster-scoped
  create/delete on Namespaces (it provisions new ones on demand) plus
  create/update/delete on Secrets, ConfigMaps, StatefulSets, etc. *within*
  whatever namespace it's operating on -- including, as of "Raw container
  shell access" above, `pods/exec` (`create`), meaning AgentHive's own
  backend can open a root shell in *any* pod matching that rule,
  cluster-wide, not just the ones it provisions itself. See
  `charts/agenthive/templates/clusterrole.yaml` for the exact,
  wildcard-free list -- review it for your own cluster's risk tolerance
  before installing.
- **A dashboard shell session runs as root, not the agent's own
  unprivileged user.** `kubectl exec`-style access (what the dashboard's
  "Shell" link does) starts a brand-new process directly in the
  container, bypassing the image's `ENTRYPOINT` -- so none of the
  per-agent entrypoint script's own chown-then-`su-exec`-down dance runs
  for it. Whoever can reach the dashboard and open a shell has root in
  that container, a materially wider blast radius than the agent process
  itself ever gets; the shell page itself says this too, not just this
  document.
- **Deleting an instance is not recoverable.** It deletes the whole
  namespace, which takes its PVCs (and, with most StorageClasses'
  `reclaimPolicy: Delete`, the underlying volumes) down with it. The UI
  requires an explicit confirm click; the API requires `?confirm=true`.
- **Egress from instance namespaces is intentionally left open.** The
  default-deny `NetworkPolicy` AgentHive applies only covers *ingress*
  -- opencode needs outbound access to git remotes, package registries, and
  whatever LLM API `opencode.json` points at, and a safe default egress
  allowlist for that is cluster/provider-specific. Add one yourself in
  `internal/instances/namespace.go` if your threat model needs it (e.g.
  these agents should never reach your internal network).

## Known gaps / natural next steps

- `Create` is still not resumable in the sense of "pick up where it left
  off" -- a failed install (e.g. `cloneRepo`'s hook erroring on a bad SSH
  key) leaves a partial namespace/PVC/failed-Job behind with no Store
  record. What changed: a same-name retry no longer silently "succeeds"
  while skipping whatever failed (confirmed this used to happen for real,
  with an SSH key that failed to parse -- `ssh-keygen -y` itself rejected
  it, same error in total isolation from git/network, so not an
  AgentHive bug -- the retry landed on `ErrPartiallyProvisioned`
  instead of a `Running` instance with a silently empty, never-cloned
  workspace). `Create` now checks Helm's own release history
  (`Installer.HasReleaseHistory`) before attempting anything and refuses
  outright if history exists, rather than letting `InstallOrUpgrade`'s
  own `driver.ErrReleaseNotFound` check fall through to its *upgrade*
  branch -- which never re-runs a pre-install hook. The fix is "refuse
  clearly," not "actually resume": you still have to `Delete` first and
  retry clean. `Delete` itself needed a matching fix: it only ever
  checked the Store for whether an instance existed, which 404'd on
  exactly the namespace a failed `Create` leaves behind (no Store record
  was ever saved for it) -- the one case an admin most needs to delete to
  recover. It now also checks the namespace directly and proceeds if
  either exists.
- Toggling `codeServerEnabled` on an existing instance can fail the Helm
  upgrade outright (immutable `volumeClaimTemplates`) -- decide whether an
  instance needs the IDE at create time; recreate the instance to add it
  later.
- No credential rotation UI -- creating a credential with a name that
  already exists is a 409, not an overwrite. To rotate a key/token today:
  delete every instance's reference to it (Update with that field cleared),
  delete the credential, create a new one, re-attach. A "rotate in place"
  endpoint (replace a credential's Secret contents, leave its name/
  references alone) would be the natural fix.
- opencode.json / credential changes applied via Update don't trigger a pod
  restart -- the ConfigMap/Secret updates immediately, but opencode reads
  them at startup, not via a live watch. See the doc comment on
  `charts/agenthive-instance/templates/opencode-config-configmap.yaml`.
- Detaching a credential from an instance (Update with it cleared) doesn't
  delete that instance's now-orphaned ssh/env Secret -- it just stops being
  referenced in Helm values. Harmless (unused, inert) but not cleaned up.
- Per-instance `ResourceQuota`/`LimitRange` sizing is a single fleet-wide
  default (`instances.DefaultConfig`), not yet exposed per instance in the
  UI the way image/storage already are.
- No general pod log/event viewer for a *persistent* instance's own
  StatefulSet pod -- `kubectl logs`/`kubectl describe` in the instance's
  namespace is still the way to debug a stuck rollout there. (Task-mode
  instances now have one, narrowly: their captured output is a first-class
  field, shown in the dashboard's "View output" page -- see "Task mode"
  above. A persistent instance's live container is also now reachable
  directly via "Raw container shell access," which covers a lot of the
  same debugging need without a dedicated log-streaming UI.) The
  ServiceAccount already has `get`/`list` on `pods` and `get` on
  `pods/log`, added for task mode's own output capture -- a real
  always-on log-tail viewer would mostly be frontend work (a streaming
  endpoint + a scrollback UI) at this point, not a new RBAC grant.
- `Create` is not resumable: a failure partway through (namespace created,
  Helm install failed) leaves a partial namespace behind with no store
  record for it yet. `Update`/a manual retry after fixing the underlying
  issue cleans it up; there's no automatic rollback.
