# Install AgentHive

AgentHive installs with one Helm chart. The chart deploys the AgentHive
server (the web UI and the REST API) as a Kubernetes Deployment, with a
Service, a persistent volume for saved configs, the cluster-wide
permissions it needs, and optionally an Ingress or a Gateway API
HTTPRoute so people can reach it. Agents themselves aren't part of the
chart: AgentHive creates each one, in its own namespace, when someone
creates an agent.

**Prefer a guided install?** Point your AI coding agent (Claude Code,
Codex, opencode, ...) at
[`agentic-install.md`](https://github.com/vadimzharov/agenthive/blob/main/agentic-install.md).
It inspects your cluster, asks a few questions, writes a `values.yaml` and
installs the chart.

## Before you start

- **A Kubernetes cluster** where you may create ClusterRoles,
  CustomResourceDefinitions and namespaces, and **Helm 3**. Release images
  are `linux/amd64` only.
- **A default StorageClass**, or set `savedConfigs.storageClassName`.
- **A NetworkPolicy-enforcing CNI** (Calico, Cilium, ...) if you want the
  network isolation between agents to actually apply. See
  [Network isolation](network.md).
- **A sign-in choice.** The `auth.mode` chart value is required and has no
  default; the chart refuses to install without it:
  - `none`: no login, everyone is an admin. Only for a cluster you alone
    can reach, for example through `kubectl port-forward` or a VPN.
  - `local`: built-in accounts with a login page.
  - `oidc`: built-in OpenID Connect sign-in; no separate proxy is needed.
  - `proxy`: an authenticating proxy (oauth2-proxy, Pomerium, Cloudflare
    Access, ...) in front of AgentHive.

  [Sign-in setup](sign-in.md) explains each one, including [OIDC mode](sign-in.md#oidc-mode). Read the
  [security model](../concepts/security-model.md) before you let anyone
  else use AgentHive.

For multi-user installations, you can set the initial agent network policy
with `networkPolicy.mode` and `networkPolicy.ingressFrom`. A NetworkPolicy-
enforcing CNI is required; after initialization, admins change the live
setting in the **Ingress** card on the **Network** page. See [Network isolation](network.md).

## Install

Release images are public on GHCR (`ghcr.io/vadimzharov/agenthive`,
`ghcr.io/vadimzharov/agenthive-agent-runtime`,
`ghcr.io/vadimzharov/agenthive-agent-tools`) and are the chart's defaults,
so you don't need to build anything. The chart values and their defaults are
listed in the [chart values reference](../reference/chart-values.md). The
full source is also in
[`charts/agenthive/values.yaml`](https://github.com/vadimzharov/agenthive/blob/main/charts/agenthive/values.yaml).

With a classic Ingress:

```sh
helm install agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
   --version <x.y.z> -n agenthive --create-namespace \
   --set auth.mode=local \
   --set ingress.enabled=true --set ingress.host=<your-host> \
   --set ingress.className=<ingress-class>
```

Or with a Gateway API `HTTPRoute`:

```sh
helm install agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
   --version <x.y.z> -n agenthive --create-namespace \
   --set auth.mode=local \
   --set httpRoute.enabled=true --set httpRoute.host=<your-host> \
   --set httpRoute.parentRefs[0].name=<your-gateway> \
   --set httpRoute.parentRefs[0].namespace=<gateway-namespace> \
   --set httpRoute.parentRefs[0].sectionName=<https-listener-name>
```

`auth.mode=local` needs HTTPS (or a port-forward to `localhost`): its
session cookie is only sent over HTTPS. Both `ingress` and `httpRoute`
accept `labels` and `annotations`.

`instanceDefaults.gatewayParentRefs` sets the Gateway that agents' own
HTTPRoutes attach to, for their [external URLs](../use/external-urls.md).
Leave it empty and agents use Ingress. **Settings → Hostnames and routing → Agent routes** in the UI
overrides it.

`instanceDefaults.agentResources` can seed resource defaults by agent
definition ID on first initialization. After initialization, values saved in
**Settings → Agent defaults → Agent resources** are authoritative and chart upgrades do not
replace them.

### Toolbox delivery for new agents

`instanceDefaults.toolsDeliveryMode` controls how new agents receive the
Toolbox and agent runtime. It defaults to `copy`, which works on every
cluster. Set it to `image-volume` only when Kubernetes and the container
runtime on each eligible node support image volumes. An agent's explicit
choice wins, and existing agents keep their saved mode when AgentHive is
upgraded.

Check whether the Kubernetes API server keeps an image volume with a server
dry run. If supported, the command prints the image reference; if the output
is empty, the API server did not keep the volume:

```sh
kubectl create --dry-run=server -f - -o jsonpath='{.spec.volumes[*].image.reference}' <<'EOF'
apiVersion: v1
kind: Pod
metadata:
  name: image-volume-check
spec:
  containers:
    - name: check
      image: registry.k8s.io/pause:3.10
      command: ["sleep", "3600"]
      volumeMounts:
        - name: probe
          mountPath: /probe
  volumes:
    - name: probe
      image:
        reference: registry.k8s.io/pause:3.10
EOF
```

The dry run cannot check image-volume support in each node's container
runtime. Before changing the default, create one test agent with **Image
volume** delivery and confirm it starts. If it does not, edit that agent and
choose **Copy**, and set the chart value back to `copy` for new agents.

`publicURL` sets AgentHive's public HTTPS URL for sign-in flows that return
from an agent's hostname. When it is empty, the chart uses the origin of
`auth.oidc.redirectURL`, then the hostname from the enabled AgentHive
HTTPRoute or Ingress. The chart also creates the `agenthive-surfaces`
Service on port `8091` for the dedicated agent-host listener.
AgentHive sign-in for terminal, browser, opencode web UI, code-server IDE,
web share and supported capability URLs is unavailable when the authentication
mode is `none` or `publicURL` cannot be resolved. External URLs can use
**Password** or **AgentHive sign-in** when the surface supports both modes.

### Optional dedicated webhook hostname

The chart can publish webhooks through a separate hostname while the UI
continues using its existing route. Configure exactly one of
`webhooks.httpRoute` or `webhooks.ingress`, with its own HTTPS hostname.
The chart creates a separate Service on port `8090`; that listener serves
only signed `POST /hooks/{id}` requests. For example, attach it to a Gateway
with TLS enabled on the selected listener:

```yaml
webhooks:
  httpRoute:
    enabled: true
    host: hooks.example.com
    parentRefs:
      - name: public-gateway
        namespace: gateway-system
        sectionName: https
```

The HTTPRoute matches `POST` and `/hooks/`. Ingress routes `/hooks/` to the
isolated Service; the receiver enforces POST for every controller. If
`auth.networkPolicy.enabled` is also set, the policy admits TCP 8090 from
any source so the Gateway can connect. Use an internet-facing route only
with HTTPS at the Gateway or Ingress.

### File uploads

Users can upload files up to `uploads.maxFileSize` per
file (default `50Mi`). This limit applies to terminal drops and the Files
tab. If AgentHive is behind an ingress controller, set its request-body
limit at least as high. For ingress-nginx with the default chart value, add
`nginx.ingress.kubernetes.io/proxy-body-size: "50m"` to the AgentHive
Ingress annotations, and raise it if you raise `uploads.maxFileSize`. An
HTTPRoute's body limit depends on its Gateway. Agent backup downloads and restore uploads can each take minutes and involve
many GiB. Set the proxy or Gateway limits for the largest backup you expect;
otherwise the transfer can stop and the UI points you back to this guidance.
For ingress-nginx, set `nginx.ingress.kubernetes.io/proxy-body-size: "0"`,
`nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"`,
`nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"`, and
`nginx.ingress.kubernetes.io/proxy-request-buffering: "off"`. The zero body
limit allows large uploads, the timeouts allow long transfers, and disabling
request buffering streams the upload. For Gateway API, configure the
implementation's request timeout on the route or policy for long uploads and
downloads.

### Without an Ingress or HTTPRoute

Leave both disabled and reach the UI with a port-forward:

```sh
kubectl -n agenthive port-forward svc/agenthive 8080:80
# then open http://localhost:8080
```

### Your own images

To run your own build, or to pull from your own registry, push all three
images there and override `image.repository`/`image.tag`,
`instanceDefaults.runtimeImage.repository`/`.tag` and
`instanceDefaults.toolsImage.repository`/`.tag`:

```sh
docker buildx build --platform linux/amd64 --build-arg VERSION=<tag> -t <registry>/agenthive:<tag> --push .
docker buildx build --platform linux/amd64 -t <registry>/agent-runtime:<tag> --push agents/agent-runtime
docker buildx build --platform linux/amd64 -t <registry>/agent-tools:<tag> --push agents/agent-tools
```

Every agent pod needs the **agent runtime** (tini, tmux, ttyd, the Claude
Code and Codex CLIs): without a runtime image, creating an agent fails.
The **toolbox** (agent-tools) is optional per agent, and can be an image
you build yourself; it only needs the same layout, `/opt/agent-tools/bin`
and `/opt/agent-tools-root`.

## Optional chat service

Set `chat.enabled: true` to run the private chat service alongside AgentHive. It uses the AgentHive image, one replica, and a persistent volume claim named `agenthive-chat`. The volume is kept when chat is turned off and is adopted again when chat is enabled. Choose a storage class that supports a single read/write mount; NFS is not supported for SQLite storage.

The chart creates the service and restricts incoming connections to AgentHive. AgentHive creates the service's certificate authority, certificate, and shared secret in a Kubernetes Secret. The chat pod has no Kubernetes service account token or Kubernetes API rights. Chat is disabled by default. To let users answer in Telegram, see [Set up Chat](chat.md).

**[Teams](../use/teams.md) needs Chat.** To let agents ask each other, set `chat.enabled: true` and turn on [sign-in](sign-in.md). Teams has no switch of its own: without Chat, the **Teams** page isn't shown.

## Optional egress proxy

Set `egressProxy.enabled: true` to install the forward proxy alongside AgentHive. It uses the AgentHive image and defaults to two replicas, with `egressProxy.drainSeconds: 600` controlling how long old pods keep existing connections during an upgrade. `egressProxy.blockedCIDRs` lists public address ranges used by your cluster (for example, pod, Service, or node ranges); the proxy refuses those destinations. `egressProxy.resources` overrides the default resource requests and limits.

Installing the proxy alone does not change agent behavior. AgentHive's Network page integration will control whether agents use it in a later release.

## In-cluster HTTPS

The chart enables AgentHive's internal HTTPS listener by default. Its Kubernetes Service
exposes port `443` for HTTPS and the existing HTTP port `80`; set
`tls.internal.enabled: false` to disable the HTTPS listener. The chart value
`clusterDomain` defaults to `cluster.local` and is used for the Kubernetes Service's
fully qualified in-cluster certificate name.

With the default TLS setting, AgentHive publishes its CA certificate to each
agent namespace. Agents can use it for trusted HTTPS requests to the
AgentHive Kubernetes Service; see [the Harness certificate details](../concepts/harness.md#agenthive-ca-certificate).
The listener is available on the Kubernetes Service as port `443` and targets the
AgentHive container's HTTPS port.

**Optional cert-manager certificate.** To use cert-manager, install its CRDs
before installing or upgrading this chart, then configure
`tls.internal.certManager.issuerRef` with an existing `Issuer` or
`ClusterIssuer` that can issue the AgentHive service certificate. The chart
creates a `Certificate` for the in-cluster Service names. If its issued Kubernetes
Secret does not contain the CA bundle as `ca.crt`, configure `caFrom` to point
to a Kubernetes ConfigMap or Secret in the AgentHive release namespace and the
key holding the CA bundle. For example, when the CA is supplied by a ConfigMap:

```yaml
tls:
  internal:
    certManager:
      issuerRef:
        kind: ClusterIssuer
        name: internal-ca
      caFrom:
        configMap: internal-ca-bundle
        key: ca.crt
```

Omit `caFrom` when the issued Kubernetes Secret includes its CA in `ca.crt`. AgentHive
keeps serving its current certificate until cert-manager and its CA are ready,
then switches after publishing trust to agent namespaces.
See the [security reference](../reference/security.md#optional-cert-manager-source)
for the trust model.

### Switch the certificate source {#internal-tls-certificate-source}

AgentHive publishes the old and new CA certificates to managed agent
namespaces before serving the new certificate. It waits five minutes after
the bundle has reached every managed namespace, then switches certificates;
it retains both CA certificates for 24 hours before retiring the old one.
The controller saves transition state so it can resume after a restart.

To switch back when using `helm upgrade --reuse-values`, explicitly clear
both optional values so the chart removes the cert-manager `Certificate`:

```sh
helm upgrade agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  --version <x.y.z> -n agenthive --reuse-values \
  --set tls.internal.certManager.issuerRef=null \
  --set tls.internal.certManager.caFrom=null
```

AgentHive keeps the cert-manager Kubernetes Secret after switching back; an administrator
may remove it after the transition is complete. Check **Settings → Cluster status →
Internal TLS** to follow readiness and transition status.

## Check the install

```sh
kubectl -n agenthive rollout status deploy/agenthive
kubectl -n agenthive port-forward svc/agenthive 18080:80 &
curl -fsS http://127.0.0.1:18080/healthz          # ok
curl -fsS http://127.0.0.1:18080/api/version      # {"version":"vX.Y.Z",...}
kubectl get crd agentinstances.agenthive.io       # installed by the chart
kubectl -n agenthive get agentinstances           # the agents, with their phase ("No resources" on a fresh install)
```

With `auth.mode=local`, sign in as the initial admin; see
[Sign-in setup](sign-in.md#local-accounts).

## After installing

1. **Harness** page, Toolbox tab: the default toolbox image is seeded from
   the chart's `instanceDefaults.toolsImage`, and the **Agent runtime**
   card shows the runtime image from `instanceDefaults.runtimeImage`. See
   [The Harness page](harness-page.md).
2. **Settings**: routing for agents' URLs (HTTPRoute or Ingress), the
   default domain, the StorageClass, and LLM gateway endpoints if you use
   one. See [Settings](settings.md).
3. **Network isolation**: with several users, keep their agents apart; see
   [Network isolation](network.md).
4. Create a first agent; [Use AgentHive](../use/index.md) walks through
   what to set up before it.

AgentHive seeds its built-in capability definitions (Kubernetes awareness,
code-server, the Kubernetes sandbox, the registry, the web share) at startup. If one is
deleted, it's re-created on the next restart. To stop offering a built-in
capability, use [field gating](users-and-access.md#field-gating-for-non-admin-users)
rather than deleting it.

## Namespaces AgentHive creates

Each agent runs in its own namespace, `hive-<id>`. Some capabilities add
more:

| Namespace | When |
|---|---|
| `hive-<id>-build` | Docker build: the BuildKit daemon and its cache |
| `hive-<id>-sandbox` | Kubernetes sandbox: workloads the agent deploys |
| `hive-<id>-registry` | Container registry |

**Admission policies.** If your cluster uses Kyverno, Gatekeeper or
namespace allowlists, make sure AgentHive can create these namespaces. The
`hive-<id>-build` namespace needs the `privileged` Pod Security level for
the BuildKit daemon; see
[Docker build isolation](harness-page.md#buildkit-isolation) for the
isolation modes, and the [security reference](../reference/security.md#namespaces-and-pod-security-admission)
for every namespace's level.

**AgentHive's own namespace.** The chart doesn't set Pod Security labels
on it. AgentHive runs non-root with a read-only root filesystem, so label
it `restricted`:

```sh
kubectl label ns agenthive \
  pod-security.kubernetes.io/enforce=restricted \
  pod-security.kubernetes.io/audit=restricted \
  pod-security.kubernetes.io/warn=restricted \
  --overwrite
```

## The built-in documentation site

AgentHive serves this documentation, matching the running version, at
`/docs/`, and the REST API reference at `/docs/api/`. The release image
includes the generated site under `/app/docs`; `/docs` redirects to
`/docs/`.

The documentation is public at AgentHive's own layer in every auth mode:
in `local` mode, no login is needed to read it. In `proxy` mode, your proxy
may still require a login before requests reach AgentHive. If the docs must
be private, restrict them at the network or proxy.

When running from source, AgentHive reads the site from `DOCS_DIR` (default
`docs-site`); the container image sets it to `/app/docs`. Custom images
must include a generated site there; if a file is missing, AgentHive
returns 404 rather than falling back to the admin UI.

## Next

- [Sign-in setup](sign-in.md): local accounts, OIDC mode, an authenticating
  proxy, or switching between them.
- [Network isolation](network.md): keeping agents apart, and what they can
  reach.
- [Upgrade, back up and uninstall](upgrade.md).

## Optional agent metrics

AgentHive can keep seven days of per-agent CPU and memory history from the cluster's metrics-server. Install metrics-server first; the chart does not install it. Enable collection with these chart values:

```yaml
metrics:
  enabled: true
  source: metrics-server
  interval: 1m
  storage:
    size: 10Gi
    storageClassName: ""
```

`metrics.enabled` defaults to `false`; when enabled, `source` must be `metrics-server` and `interval` must be at least `1m`. The storage class defaults to the cluster default. The dedicated metrics volume defaults to 10Gi, the documented minimum. At about 500 agents, four containers per agent, one sample per minute and seven days retained, expected data is about 1.9 GB; allow room for filesystem overhead and growth.

Enabling metrics adds `get` and `list` access to `pods` in the `metrics.k8s.io` API group to AgentHive's ClusterRole, creates a dedicated PVC, and mounts it in the AgentHive pod. Without metrics-server, the feature stays enabled but collection reports unavailable and retries. The [Metrics tab](../use/agent-page.md#metrics) and [Agent metrics card in Settings](settings.md#agent-metrics) explain the status.
