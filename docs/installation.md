# Installation

Install AgentHive with its Helm chart. The chart deploys one Deployment
(admin UI + REST API), a Service, a PVC for saved configs, cluster-wide RBAC,
and optionally an Ingress or a Gateway API HTTPRoute.

**Prefer a guided install?** Point your AI coding agent (Claude Code, Codex,
opencode, ...) at [`agentic-install.md`](../agentic-install.md). It inspects
your cluster, asks a few questions, writes a `values.yaml` and installs the
chart.

## Before you start

- Kubernetes with permission to create ClusterRoles and namespaces, and Helm 3.
- A default StorageClass, or set `savedConfigs.storageClassName`.
- A plan for access control: **AgentHive has no login.** Anyone who can reach
  it has full control. Keep it behind port-forward, a VPN, or an
  authenticating proxy (oauth2-proxy, SSO forward-auth, Cloudflare Access).
  See [security.md](security.md).
- Release images are `linux/amd64` only.

## Deploying for real

1. Install AgentHive from the published chart. Release images are public
   on GHCR (`ghcr.io/vadimzharov/agenthive`,
   `ghcr.io/vadimzharov/agenthive-agent-tools`) and are the chart's
   defaults, so you don't need to build anything. The
   `charts/agenthive/values.yaml` comments document every option. Via
   classic Ingress:
   ```sh
   helm install agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
     --version <x.y.z> -n agenthive --create-namespace \
     --set ingress.enabled=true --set ingress.host=<your-host> \
     --set ingress.className=<ingress-class>
   ```
   ...or via Gateway API `HTTPRoute`:
   ```sh
   helm install agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
     --version <x.y.z> -n agenthive --create-namespace \
     --set httpRoute.enabled=true --set httpRoute.host=<your-host> \
     --set httpRoute.parentRefs[0].name=<your-gateway> \
     --set httpRoute.parentRefs[0].namespace=<gateway-namespace> \
     --set httpRoute.parentRefs[0].sectionName=<https-listener-name>
   ```
   To run your own build instead, build and push both images and override
   `image.repository`/`image.tag` and
   `instanceDefaults.toolsImage.repository`/`.tag`:
   ```sh
   docker buildx build --platform linux/amd64 --build-arg VERSION=<tag> -t <registry>/agenthive:<tag> --push .
   docker buildx build --platform linux/amd64 -t <registry>/agent-tools:<tag> --push agents/agent-tools
   ```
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
[`charts/agenthive/values.yaml`](../charts/agenthive/values.yaml).

## Without an Ingress or HTTPRoute

Leave both disabled and reach the UI with a port-forward:

```sh
kubectl -n agenthive port-forward svc/agenthive 8080:80
# then open http://localhost:8080
```

## Checking the install

```sh
kubectl -n agenthive rollout status deploy/agenthive
kubectl -n agenthive port-forward svc/agenthive 18080:80 &
curl -fsS http://127.0.0.1:18080/healthz          # ok
curl -fsS http://127.0.0.1:18080/api/version      # {"version":"vX.Y.Z"}
```

## After installing

1. Check the **Harness** page: the default agent-tools image is seeded from
   the chart's `instanceDefaults.toolsImage`.
2. Review **Settings**: routing for instance URLs (HTTPRoute or Ingress), the
   default domain, the StorageClass, and LiteLLM endpoints if you use one.
3. Add **Credentials** (an `ANTHROPIC_API_KEY` or `LITELLM_API_KEY` env
   bundle, an SSH deploy key for private repositories).
4. Create an instance. See the [UI guide](ui-guide.md).

## Upgrading

Upgrade in place with the same release name and namespace, and your values
file:

```sh
helm upgrade agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  --version <x.y.z> -n agenthive -f agenthive-values.yaml
```

Read the release notes of every version you skip. Running agent instances
keep running during the upgrade; only the AgentHive pod restarts. Never
uninstall and reinstall to upgrade: that deletes the saved-configs PVC.

## Uninstalling

Delete the agent instances from the UI first. Each one lives in its own
namespace and Helm release, and uninstalling AgentHive doesn't remove them.
Then:

```sh
helm uninstall agenthive -n agenthive
```

The `agenthive-saved-configs` PVC is deleted with the release.

## Gateway API and the default NetworkPolicy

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
