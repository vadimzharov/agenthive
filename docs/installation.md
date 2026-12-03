# Installation

Install AgentHive with its Helm chart. The chart deploys one Deployment
(admin UI + REST API), a Service, a PVC for saved configs, cluster-wide RBAC,
and optionally an Ingress or a Gateway API HTTPRoute.

**Prefer a guided install?** Point your AI coding agent (Claude Code, Codex,
opencode, ...) at [`agentic-install.md`](https://github.com/vadimzharov/agenthive/blob/main/agentic-install.md). It inspects
your cluster, asks a few questions, writes a `values.yaml` and installs the
chart.

## Before you start

- Kubernetes with permission to create ClusterRoles, CustomResourceDefinitions
  and namespaces, and Helm 3. The chart installs the CRD
  `agentinstances.agenthive.io`: each agent instance is an `AgentInstance`
  in AgentHive's namespace.
- A default StorageClass, or set `savedConfigs.storageClassName`.
- A plan for access control. The `auth.mode` chart value is **required**
   and has no default; the chart refuses to render without it. Accepted
   values:
  - `none` (no login, everyone is admin — keep AgentHive behind port-forward,
    a VPN, or an authenticating proxy, see [security.md](security.md));
 - `local` (built-in accounts, bcrypt-only htpasswd Secret, login page in
     the UI, see below);
  - `proxy` (an authenticating proxy in front of AgentHive, see below).
- Release images are `linux/amd64` only.

## Deploying for real

1. Install AgentHive from the published chart. Release images are public
   on GHCR (`ghcr.io/vadimzharov/agenthive`,
   `ghcr.io/vadimzharov/agenthive-agent-runtime`,
   `ghcr.io/vadimzharov/agenthive-agent-tools`) and are the chart's
   defaults, so you don't need to build anything. The
   `charts/agenthive/values.yaml` comments document every option. Via
   classic Ingress:
   ```sh
   helm install agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
      --version <x.y.z> -n agenthive --create-namespace \
      --set auth.mode=none \
      --set ingress.enabled=true --set ingress.host=<your-host> \
      --set ingress.className=<ingress-class>
   ```
   ...or via Gateway API `HTTPRoute`:
   ```sh
   helm install agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
      --version <x.y.z> -n agenthive --create-namespace \
      --set auth.mode=none \
      --set httpRoute.enabled=true --set httpRoute.host=<your-host> \
      --set httpRoute.parentRefs[0].name=<your-gateway> \
      --set httpRoute.parentRefs[0].namespace=<gateway-namespace> \
      --set httpRoute.parentRefs[0].sectionName=<https-listener-name>
   ```
   To run your own build, or to pull from your own registry, push all
   three images there and override `image.repository`/`image.tag`,
   `instanceDefaults.runtimeImage.repository`/`.tag` and
   `instanceDefaults.toolsImage.repository`/`.tag`:
   ```sh
   docker buildx build --platform linux/amd64 --build-arg VERSION=<tag> -t <registry>/agenthive:<tag> --push .
   docker buildx build --platform linux/amd64 -t <registry>/agent-runtime:<tag> --push agents/agent-runtime
   docker buildx build --platform linux/amd64 -t <registry>/agent-tools:<tag> --push agents/agent-tools
   ```
   Every agent pod needs the **agent runtime** (tini, tmux, ttyd, the
   Claude/Codex CLIs): without a runtime image, creating an instance fails.
   The **toolbox** (agent-tools) is optional per instance, and can be an
   image you build yourself. It only needs the same layout:
   `/opt/agent-tools/bin` and `/opt/agent-tools-root`.
   Both `ingress` and `httpRoute` accept `labels` and `annotations`.
   `instanceDefaults.gatewayParentRefs` sets the Gateway that agent
   instances' own HTTPRoutes attach to. Leave it empty and agent instances
   use Ingress. Settings -> Routing in the UI overrides it.
2. Create an instance from the UI (or `POST /api/instances`). AgentHive
   creates the target namespace, applies a
   `ResourceQuota`/`LimitRange`/default-deny `NetworkPolicy`, writes any
   SSH/env secrets, and installs `charts/agenthive-instance` into it as a
   Helm release named after the instance.

Every chart option is documented in the comments of
[`charts/agenthive/values.yaml`](https://github.com/vadimzharov/agenthive/blob/main/charts/agenthive/values.yaml).

File uploads allow up to `uploads.maxFileSize` per file (default `50Mi`).
The same value limits terminal drops and the Files tab. If AgentHive is
behind an ingress controller, keep its request-body limit at least as large.
For ingress-nginx with the default chart value, add
`nginx.ingress.kubernetes.io/proxy-body-size: "50m"` to the AgentHive
Ingress annotations; raise it when you raise `uploads.maxFileSize`. An
HTTPRoute's body limit depends on its Gateway.

## Local accounts (auth.mode=local)

With `auth.mode=local`, AgentHive reads user credentials from a Kubernetes
Secret in htpasswd format (bcrypt only). On first start it creates the users
Secret with a single admin user (the first entry of `auth.local.adminUsers`,
default `admin`) and a randomly generated password. The password is stored in
the Secret `agenthive-initial-admin` (keys `username` and `password`). Read it
with:

```sh
kubectl -n agenthive get secret agenthive-initial-admin -o jsonpath='{.data.username}' | base64 -d
kubectl -n agenthive get secret agenthive-initial-admin -o jsonpath='{.data.password}' | base64 -d
```

The initial-admin Secret is created only once. If the users Secret already
exists (e.g. from a previous install), no initial admin is created.

To add or change users, write the htpasswd content to the Secret. The command
below replaces the Secret's whole content, so **start from the current users**:
a file holding only the new user would delete everyone else, the admin
included.

```sh
# Current users (keeps the admin and everyone else)
kubectl -n agenthive get secret agenthive-local-users \
  -o jsonpath='{.data.htpasswd}' | base64 -d > /tmp/htpasswd
# Add a user (htpasswd -nbB produces bcrypt). To change a password, delete
# that user's line first, then add it again.
htpasswd -nbB bob 'some-password' >> /tmp/htpasswd
kubectl -n agenthive create secret generic agenthive-local-users \
  --from-file=htpasswd=/tmp/htpasswd --dry-run=client -o yaml | kubectl apply -f -
rm /tmp/htpasswd
```

AgentHive watches the Secret and picks up changes within seconds. Changing a
user's hash invalidates all their existing sessions immediately. No restart
is needed.

Chart values for local auth:

| Value | Default | Description |
|---|---|---|
| `auth.local.adminUsers` | `[admin]` | List (or single string) of usernames that get the `admin` role. Only the first entry is used for the initial admin. |
| `auth.local.usersSecret` | `agenthive-local-users` | Name of the Secret holding the htpasswd content. |

## Proxy mode (auth.mode=proxy)

With `auth.mode=proxy`, AgentHive trusts an authenticating proxy sitting in
front of it (oauth2-proxy, Pomerium, Cloudflare Access, etc.). The proxy
handles authentication and forwards identity information to AgentHive.

Two trust modes:

**`trust: jwt` (recommended):** The proxy forwards a signed JWT. AgentHive
verifies the signature against the IdP's JWKS. Configure:

```yaml
auth:
  mode: proxy
  proxy:
    trust: jwt
    jwt:
      header: Authorization        # "Bearer <token>" (default)
      issuerURL: https://sso.example.com/realms/x  # OIDC discovery
      # OR explicit JWKS URL (Cloudflare Access, Pomerium):
      # jwksURL: https://team.cloudflareaccess.com/cdn-cgi/access/certs
      audience: agenthive           # client ID / AUD tag
      claims:                       # claim paths for identity
        subject: sub
        email: email
        name: name
        groups: groups              # or "realm_access.roles" for Keycloak
    adminGroups: [hive-admins]     # groups that are admin
    adminUsers: [alice@example.com] # emails that are admin (break-glass)
```

**`trust: sharedSecret` (fallback):** The proxy injects a shared secret.
Create a Kubernetes Secret with the shared value, then configure:

```yaml
auth:
  mode: proxy
  proxy:
    trust: sharedSecret
    sharedSecret:
      existingSecret: agenthive-proxy-secret  # key "secret"
      header: X-AgentHive-Proxy-Auth
      userHeader: Remote-User
      emailHeader: Remote-Email
      groupsHeader: Remote-Groups
    adminGroups: [hive-admins]
    adminUsers: [alice@example.com]
```

**oauth2-proxy example:** run oauth2-proxy in front of AgentHive (as the
upstream, or via your ingress's `auth_request`) with:

- `--pass-authorization-header`: forwards the ID token as
  `Authorization: Bearer …`, which AgentHive verifies (`auth.proxy.jwt.audience`
  = the client ID).
- `--skip-auth-route=GET=^/api/instances/[^/]+/(terminal|browser)/t/`: lets
  the sandboxed Terminal/Browser frames' requests through; their path token
  authenticates them. Without it the terminal shows "Press ⏎ to Reconnect".
- `--api-route=^/api/`: answers unauthenticated API calls with `401`
  instead of redirecting to the IdP, so the UI can show "Session expired".
- `--cookie-refresh` shorter than the IdP's ID-token lifetime (e.g. `50m` for
  a 1 h token).

**NetworkPolicy (optional):** Set `auth.networkPolicy.enabled: true` and
`auth.networkPolicy.from` to restrict ingress to AgentHive's pod to only
the proxy's namespace. See [security.md](security.md) for details.

**Isolating users' agents from each other (`networkPolicy`):** with
several users, set `networkPolicy.exposedPorts: restricted` so other
users' agents can't reach an agent's UI ports, registry or buildkitd. It
needs a CNI that enforces NetworkPolicy, and `networkPolicy.ingressFrom`
set to the peers your ingress controller or Gateway connects from:

```yaml
networkPolicy:
  exposedPorts: restricted     # open (default) | restricted; ignored under auth.mode=none
  ingressFrom:                 # raw NetworkPolicyPeer objects
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: ingress-nginx
  ciliumGatewayIngress: auto   # auto (default) | false
```

On Cilium's Gateway API, `ingressFrom` can't match the Gateway's
host-network proxy; `ciliumGatewayIngress: auto` adds a `CiliumNetworkPolicy`
for it when the Cilium CRD exists. See
[security.md](security.md) ("Isolation between instance namespaces") for
exactly what each mode allows.

## Switching auth.mode on an existing install

Everything a user owns -- agents, credentials, repositories, saved configs --
is stored under their *subject*, and the subject depends on the mode:
`none:` in `none` mode, `local:<user>` in `local` mode, `jwt:<issuer>#<sub>`
or `header:<user>` in `proxy` mode. Switching modes therefore gives every
user a new identity:

- **`none` → `local` or `proxy`:** everything stays owned by `none:`
  ("Unowned", admin-only). Admins hand objects out with **Change owner**,
  sharing, or the bulk move below (from `none:`).
- **`local` ↔ `proxy` (either direction):** objects stay owned by the old
  subjects, which nobody can sign in as any more. Users see nothing of
  theirs until an admin moves it.

To move a user's objects to their new identity:

1. Have the user sign in once under the new mode.
2. In **Settings → Owners**, find their old identity (marked *Can't sign in
   with the current auth mode*), click **Move to…**, pick their new
   identity, **Preview**, then **Move**. Or use the API:
   `POST /api/owners/rekey` with `{"from": "local:alice", "to": "<new
   subject>", "dryRun": true}`, then again without `dryRun` (see
   [api/reference/](api/index.md)).
3. If the new identity already owns something with the same name, nothing
   moves and the clashing names are listed: rename or delete one side and
   retry.

Running agents keep running through all of this; nothing is restarted.

## Without an Ingress or HTTPRoute

Leave both disabled and reach the UI with a port-forward:

```sh
kubectl -n agenthive port-forward svc/agenthive 8080:80
# then open http://localhost:8080
```

## Built-in documentation site

AgentHive serves the generated, version-matched product guide at `/docs/` and
REST API reference at `/docs/api/`. The release image includes the generated
site under `/app/docs`; it is served by the AgentHive process, so the docs
match the running release. The `/docs` URL redirects to `/docs/`.

The documentation routes are public at the AgentHive application layer in
all auth modes. In `local` mode, no login is required to read them. In `proxy`
mode, the configured proxy may still require authentication before requests
reach AgentHive. In `none` mode, the same network boundary you use for the
admin UI should protect the site.

Source runs read `DOCS_DIR` (default `docs-site`). The container image sets it
to `/app/docs`. Custom images must include a generated documentation site at
the configured directory; if the directory or requested file is missing,
AgentHive returns 404 rather than falling back to the admin UI. HTML pages and
unhashed files use `Cache-Control: no-cache` and an ETag for revalidation;
content-hashed assets use a one-year immutable cache.

## Checking the install

```sh
kubectl -n agenthive rollout status deploy/agenthive
kubectl -n agenthive port-forward svc/agenthive 18080:80 &
curl -fsS http://127.0.0.1:18080/healthz          # ok
curl -fsS http://127.0.0.1:18080/api/version      # {"version":"vX.Y.Z"}
kubectl get crd agentinstances.agenthive.io       # installed by the chart
kubectl -n agenthive get agentinstances           # the instances, with their phase ("No resources" on a fresh install)
```

## After installing

1. Check the **Harness** page (Toolbox tab): the default agent-tools image
   is seeded from the chart's `instanceDefaults.toolsImage`, and the
   **Agent runtime** card shows the runtime image from
   `instanceDefaults.runtimeImage`.
2. Review **Settings**: routing for instance URLs (HTTPRoute or Ingress), the
   default domain, the StorageClass, and LLM gateway endpoints if you use one.
3. Add **Credentials** (an `ANTHROPIC_API_KEY` or `LLM_API_KEY` env
   bundle, an SSH deploy key for private repositories).
4. Create an instance. See the [UI guide](ui-guide.md).

**Built-in capability definitions.** AgentHive seeds built-in
`AgentCapability` definitions (k8s-awareness, code-server, k8s-sandbox,
registry) at startup from embedded YAML. If deleted, they are re-created
on the next restart. To stop offering a built-in, disable it with user
field gating; don't delete the CR.

## Instance namespaces and buildkit isolation

Each agent instance runs in its own namespace (`hive-<id>`). When
`capabilities.buildkit` is present, a second namespace `hive-<id>-build` is created
for the buildkitd Deployment, Service, and cache PVC. When
`capabilities.k8s-sandbox` is present, a third namespace `hive-<id>-sandbox` is used
for the agent's deployed workloads. When the registry capability is on,
`hive-<id>-registry` is created for the container registry (PSA
`restricted`). Other extension capabilities with a `namespace` block in
their definition (e.g. k8s-sandbox) also get a dedicated namespace
(`hive-<id>-<shortName>`). See [security.md](security.md) for the full
namespace layout and Pod Security Standard levels.

**Admission policies.** If your cluster uses Kyverno, Gatekeeper, or
namespace allowlists, ensure AgentHive can create `hive-*-build`,
`hive-*-sandbox`, and `hive-*-registry` namespaces. The registry pod runs
under PSA `restricted`.

**Buildkit isolation modes.** The default isolation mode is **rootless**:
buildkitd runs as UID 1000, non-privileged, with no `hostPID`, in the
separate `hive-<id>-build` namespace. The admin can change the default on
the Harness page:

- **Rootless** (default): non-privileged, UID 1000. By default uses pod
  user namespaces (`hostUsers: false`), which requires Kubernetes >= 1.33
  and runtime support. With user namespaces, UID 0 inside a build container
  maps to a high UID on the node — it is *not* root. The toggle can be
  disabled if the cluster doesn't support pod user namespaces.
- **Kata**: runs buildkitd inside a lightweight VM. Requires a
  RuntimeClass on the cluster. The container is `privileged: true` inside
  the VM, but the VM isolates it from the node. Opt-in only.
- **Privileged** (escape hatch): full node access. Use only when rootless
  cannot handle a particular build.

**AgentHive namespace Pod Security.** The `agenthive` namespace has no PSA
labels set by the chart. Since AgentHive runs as a non-root user with a
read-only root filesystem and `RuntimeDefault` seccomp/AppArmor, admins
should label it `restricted`:

```sh
kubectl label ns agenthive \
  pod-security.kubernetes.io/enforce=restricted \
  pod-security.kubernetes.io/audit=restricted \
  pod-security.kubernetes.io/warn=restricted \
  --overwrite
```

See [security.md](security.md) for the full security model, including the
AgentHive ClusterRole and API-key threat model.

## Upgrading

After upgrading AgentHive, existing agents use `$AGENTHIVE_UPLOADS_DIR` on the
same Data volume when you update the agent and restart it. Existing uploaded
files are retained. Until then, upload requests return 409 with an update
instruction.

For how an AgentHive release affects existing agent releases—and when to use Update versus Restart—see [Agent lifecycle](agent-lifecycle.md).

**Prefer a guided upgrade?** Point your AI coding agent at
[`agentic-upgrade.md`](https://github.com/vadimzharov/agenthive/blob/main/agentic-upgrade.md). It finds your install, reads
the release notes of every version you skip, proposes the values-file
changes, and upgrades and verifies after you confirm.

> [!IMPORTANT]
> **Upgrading from below v0.3.0 to v0.3.0 or newer** needs a second step:
> instances created before v0.3.0 keep running but are no longer managed
> (they disappear from the UI and API) until they're moved to their new
> `hive-<id>` namespaces. Hand
> [`agentic-migrate-v0.3.md`](https://github.com/vadimzharov/agenthive/blob/main/agentic-migrate-v0.3.md) to your agent
> right after the upgrade; it migrates them one at a time, keeping logins,
> session history, files and hostnames.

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

Upgrade in place, with the same release name and namespace, and pass your
values file explicitly:

```sh
helm upgrade agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  --version <x.y.z> -n agenthive -f agenthive-values.yaml
```

> [!IMPORTANT]
> **Upgrading from v0.5.1 or earlier** requires `auth.mode` to be set. If your
> values file doesn't include it, add `auth.mode: none` or pass
> `--set auth.mode=none` on the command line. Without it, the chart will
> fail to render.

- Prefer `-f <your values file>` over `--reuse-values`. `--reuse-values`
  keeps every value from the previous install, including old image
  overrides, and ignores new chart defaults.
- If you lost your values file, `helm get values agenthive -n agenthive`
  prints the values you set.
- Only the AgentHive pod restarts. Running agent instances aren't touched.
- Never uninstall and reinstall to upgrade: that deletes the saved-configs
  PVC.

> [!NOTE]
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
> upgrading to 0.1.0 itself, switch the Deployment to `Recreate` first, or
> while it's stuck:
>
> ```sh
> kubectl -n agenthive patch deploy agenthive --type merge \
>   -p '{"spec":{"strategy":{"type":"Recreate","rollingUpdate":null}}}'
> ```

> [!IMPORTANT]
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

### 3. After the upgrade

- **Agent-tools image.** The chart's `instanceDefaults.toolsImage` only seeds
  the **Harness** catalog while that catalog is still empty, so upgrading
  the chart doesn't change the tools image of an existing install. If the release
  notes recommend a newer agent-tools release, add it on the Harness page
  (Toolbox tab) and make it the default.
- **Agent-runtime image.** Unlike the toolbox, `instanceDefaults.runtimeImage`
  is read on every start, so a newer chart default takes effect by itself.
  A runtime image saved on the Harness page (Toolbox tab → **Agent
  runtime**) overrides it, field by field: clear the tag there to follow
  the chart again. If you mirror images to your own registry, mirror the
  new agent-runtime tag too, and set `instanceDefaults.runtimeImage`.
- **Instance records are `AgentInstance` resources.** v0.4.0 moved each
  instance's record from its `instance-<name>` ConfigMap into an
  `AgentInstance` on its first start (same ID and namespace; no pod
  restarts), logging `store: migrated instance ...` per instance, and kept
  the ConfigMaps as its rollback path. **Releases after v0.4.0 can't do
  that migration**: from an older version, upgrade to v0.4.0 first, check
  that `kubectl -n agenthive get agentinstances` lists every instance, then
  upgrade further. Later releases delete the migrated ConfigMaps on their
  first start (`store: deleted old instance record ...`). If they find a
  record that was never migrated, they don't start (the pod crash-loops),
  change nothing, and name the records in the log.
- **Existing instances** keep running the configuration they were created
  with. Changes that apply on an instance's next update (routing, capability
  images, sandbox quotas) reach it when you edit and save it; the instance
  shows **Restart pending** if the change needs a pod restart.

### Rolling back

```sh
helm history agenthive -n agenthive
helm rollback agenthive <revision> -n agenthive
```

Rolling back to v0.4.0 or later works. Rolling back to a release from
before the `AgentInstance` migration (v0.3.x or older) isn't possible once
a release after v0.4.0 has started: it deletes the old `instance-<name>`
ConfigMaps those versions read, so they would see no instances at all.

## Backing up

See the [Storage reference](storage.md) for a scoped inventory of AgentHive's
Kubernetes objects and PVC-backed data. It is not a tested restore procedure;
include the control-plane resources and persistent storage relevant to your
installation in your established backup plan.

## Uninstalling

Delete the agent instances from the UI first, and wait until they're gone
from the list. Each one lives in its own namespace and Helm release, and
uninstalling AgentHive doesn't remove them. Then:

```sh
helm uninstall agenthive -n agenthive
```

The `agenthive-saved-configs` PVC is removed with the release; the backing
PV outcome depends on its reclaim policy. Both CRDs
(`agentinstances.agenthive.io` and `agentcapabilities.agenthive.io`) are
**kept** (`helm.sh/resource-policy: keep`). Uninstall does not run instance
teardown: records, instance namespaces, releases, workloads and dynamically
managed objects can remain, without the controller managing them. Review the
[Storage reference](storage.md) for the inventory and lifecycle limits before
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

## Gateway API and the default NetworkPolicy

With `networkPolicy.exposedPorts: open` (the default), the
`allow-exposed-ports` NetworkPolicy (see
`internal/instances/networkpolicy_multiuser.go`) was specifically verified against a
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

In `restricted` mode the same problem returns, since the allow rule is then
scoped to selectable peers: on Cilium's Gateway this is what
`networkPolicy.ciliumGatewayIngress: auto` is for (see "Isolating users'
agents from each other" above).
