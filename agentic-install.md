# Agentic install: AgentHive on Kubernetes

This file is written for an AI coding agent (Claude Code, Codex, opencode,
...). A user hands it to you with something like *"Install AgentHive on my
cluster, follow agentic-install.md"*. Follow the steps in order. Only the
user can answer the questions in step 3, so ask them. Don't guess.

What you are installing: the `charts/agenthive` Helm chart from this
repository. It deploys AgentHive's control plane, a single Deployment that
serves the admin UI and REST API, plus a Service, a PVC, RBAC and,
optionally, an Ingress or a Gateway API HTTPRoute. AgentHive then creates
coding-agent instances in their own namespaces when the user asks it to.
See `docs/architecture.md` for the architecture and `docs/admin/install.md`
for the same install described for humans.

## Ground rules

- **Read-only until the user confirms.** Steps 1 and 2 only inspect the
  cluster. Don't create or modify anything until the user approves the
  generated `values.yaml` in step 5.
- **The chart grants cluster-wide RBAC.** It creates a `ClusterRole` and a
  `ClusterRoleBinding` (see `charts/agenthive/templates/clusterrole.yaml`)
  that can create and delete namespaces, Secrets, workloads and
  RoleBindings. Tell the user this before installing.
- **Never handle secret values.** Don't ask for registry passwords, tokens
  or TLS private keys in chat, and never write them into `values.yaml`.
  When a Secret is needed (image pull credentials, a TLS certificate), give
  the user the command to run themselves (in Claude Code they can prefix it
  with `!`). Afterwards, check only that the Secret exists, by name.
- **AgentHive has no authentication in `auth.mode=none`.** Anyone who can
    reach the UI can create agents and store credentials. The `local` mode
    provides built-in accounts, and `proxy` mode integrates with existing
    SSO/oauth2-proxy setups. Make sure the user understands the access
    control choice before you expose it beyond the cluster (question 6).
- Use the user's current kubeconfig context unless they name another one.
  Pass `--kube-context`/`--context` explicitly if they do.

## Step 1: Check prerequisites

Run these and report any failures before going further:

```sh
kubectl version
helm version                           # Helm 3.x is required
kubectl config current-context
kubectl auth can-i create clusterroles  # must be "yes"
kubectl auth can-i create namespaces    # must be "yes"
kubectl auth can-i create customresourcedefinitions  # must be "yes": the chart installs agentinstances.agenthive.io
```

Confirm the context name with the user: *"I'm about to install into
context `<name>`. Is that the right cluster?"*

You also need this repository checked out (for `charts/agenthive`). If
you aren't already running inside it, ask the user where it is, or clone
it.

## Step 2: Discover the cluster (read-only)

Gather facts so you can offer concrete choices instead of open questions:

```sh
# Existing install? Then stop here and follow agentic-upgrade.md instead.
# (Instances show up too, as chart agenthive-instance-*; only a chart
# named agenthive-<version> is AgentHive itself.)
helm list -A | grep -i agenthive

# Ingress options
kubectl get ingressclass
#   the default class has annotation ingressclass.kubernetes.io/is-default-class=true

# Gateway API options (only if the CRDs exist)
kubectl api-resources --api-group=gateway.networking.k8s.io
kubectl get gateway -A -o custom-columns='NS:.metadata.namespace,NAME:.metadata.name,CLASS:.spec.gatewayClassName,LISTENERS:.spec.listeners[*].name,HOSTNAMES:.spec.listeners[*].hostname'

# TLS automation
kubectl get clusterissuer 2>/dev/null

# Storage for the saved-configs PVC
kubectl get storageclass
```

## Step 3: Ask the user

Ask everything in one message, numbered, with the options you discovered
and a suggested default for each. Then ask follow-ups only for answers that
are missing or ambiguous.

1. **Namespace and release name.** Default: `agenthive` for both.

2. **Chart version / images.** Default: the latest release of
   `oci://ghcr.io/vadimzharov/charts/agenthive` (list them with `gh release
   list -R vadimzharov/agenthive` or ask the user), which pulls the public
   GHCR images (`ghcr.io/vadimzharov/agenthive`,
   `ghcr.io/vadimzharov/agenthive-agent-runtime`,
   `ghcr.io/vadimzharov/agenthive-agent-tools`) -- nothing to build. Release
   images are linux/amd64 only. Only if the user wants their own build,
   build and push it from this repo's root `Dockerfile` (needs `docker
   buildx` or podman and a registry they're logged in to) and set
   `image.repository`/`image.tag`:
   ```sh
   docker buildx build --platform linux/amd64 --build-arg VERSION=<tag> -t <registry>/agenthive:<tag> --push .
   ```
   Use the cluster nodes' architecture (`kubectl get nodes -o wide`). If
   the registry is private, ask for the name of an existing
   `kubernetes.io/dockerconfigjson` Secret, or have the user create one in
   the target namespace (step 6 creates the namespace first):
   ```sh
   kubectl -n <namespace> create secret docker-registry <name> \
     --docker-server=<registry> --docker-username=<user> --docker-password=<password>
   ```

3. **Agent-runtime and agent-tools images.** Default: the public
   `ghcr.io/vadimzharov/agenthive-agent-runtime` and
   `ghcr.io/vadimzharov/agenthive-agent-tools` releases the chart pins in
   `instanceDefaults.runtimeImage` and `instanceDefaults.toolsImage` --
   keep them unless the user wants their own or can't pull from GHCR.
   - The **agent runtime** is mounted into every agent pod: it boots the
     pod and runs the terminal and the agent CLI. It's required. Without
     one, creating an instance fails.
   - The **toolbox** (agent-tools) is optional per instance and only adds
     tools (git, kubectl, helm, ...). A custom toolbox only needs the layout
     (`/opt/agent-tools/bin`, `/opt/agent-tools-root`), nothing the runtime
     provides.

   To use custom builds or a mirror, push them and set both values:
   ```sh
   docker buildx build --platform linux/amd64 -t <registry>/agent-runtime:<tag> --push agents/agent-runtime
   docker buildx build --platform linux/amd64 -t <registry>/agent-tools:<tag> --push agents/agent-tools
   ```
   Agent pods pull these images in their own namespaces, so they should be
   pullable without credentials, or the user must set up registry
   credentials for agent namespaces separately.

4. **How to expose the AgentHive UI.** Offer only what step 2 found:
   - **Ingress.** Ask for the hostname and the IngressClass (default: the
     cluster's default class). Ask about TLS: none (terminated upstream),
     an existing TLS Secret (name), or cert-manager (which ClusterIssuer;
     it becomes the `cert-manager.io/cluster-issuer` annotation and the
     chart's `tls.secretName` is where cert-manager stores the
     certificate).
   - **HTTPRoute** (Gateway API). Ask for the hostname and which Gateway:
     name, namespace and listener `sectionName`, from the discovered list.
     TLS is configured on that Gateway's listener, not in this chart.
   - **None.** The UI is only reachable with
     `kubectl -n <ns> port-forward svc/agenthive 8080:80`. This is the
     safest choice when no auth proxy is available.

5. **Labels and annotations** for the Ingress or HTTPRoute: any the
   cluster needs, such as external-dns, auth-proxy annotations, or team
   labels. For ingress-nginx, suggest these annotations so the browser
   shell and terminal websockets aren't cut off after 60s:
   ```yaml
   nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
   nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
   ```

   **Optional webhook hostname.** If the user plans to receive signed
   webhooks, offer a separate HTTPS hostname using
   `webhooks.httpRoute` or `webhooks.ingress`. Ask for its hostname and,
   for an HTTPRoute, the Gateway name, namespace and HTTPS listener. It
   routes only to the isolated webhook Service on port 8090; leave both
   webhook route values disabled if the user does not request it.

6. **Access control.** If exposing via Ingress or HTTPRoute: *"AgentHive
    has no login in `auth.mode=none`. What will protect this URL? Options:
    (a) `auth.mode=local` for built-in accounts (bcrypt htpasswd, login page,
     session cookies); (b) `auth.mode=oidc` with built-in OpenID Connect (no
     proxy needed); (c) `auth.mode=proxy` with oauth2-proxy / SSO forward-auth
     (JWT verification or shared-secret); (d) VPN-only DNS; (e) Cloudflare Access;
    (f) nothing."* If the answer is "nothing" and the host is publicly resolvable,
    warn the user clearly and recommend port-forward (option "None") or
    `auth.mode=local` instead. Their decision stands, but record it in your
    final report.

7. **Routing for agent instances.** Each agent instance gets its own
   hostnames. Should those use an HTTPRoute on a Gateway (which one) or
   classic Ingress? This sets `instanceDefaults.gatewayParentRefs`; empty
   means Ingress. An admin can change it later under Settings -> Routing.

8. **Storage for saved configs.** StorageClass (default: the cluster
   default) and size (default `5Gi`).

9. **Network isolation between users.** Only if `auth.mode` is `local` or
   `proxy` and there will be multiple users: *"Should agents from different
   users be isolated from each other at the network level? This requires a
   CNI that enforces NetworkPolicy (Calico, Cilium, kube-router — not plain
   flannel). Options: (a) yes, restrict cross-user access; (b) no, leave
   open."* If yes, set `networkPolicy.mode: restricted` and
   `networkPolicy.ingressFrom` to the peers your ingress controller or
   Gateway connects from. On Cilium's Gateway API, use
   `networkPolicy.mode: restricted-cilium` instead: Cilium's proxy runs on
   the host network, and no standard peer matches it. These values only
   seed the setting on the first start; after that an admin changes it on
   the Settings page.

10. **Field gating for non-admin users.** Only if `auth.mode` is `local`
     or `proxy` and there will be non-admin users: *"By default non-admin
     users cannot set hostname overrides, buildkit, the k8s sandbox, or
     choose a runtime class, and can only use the default agent image and
     tools images from the Harness catalog. Should any of these
     be allowed for non-admin users?"* If the user wants to allow any, note
     it — the admin can toggle them later in Settings → User field gating.

11. **Buildkit isolation.** If the user enables buildkit on any instance,
     explain: *"Buildkitd runs in a separate namespace (`hive-<id>-build`)
     with Pod Security `privileged`. The default isolation mode is
     **rootless** (UID 1000, non-privileged, no `hostPID`). Pod user
     namespaces (`hostUsers: false`) are on by default and require
     Kubernetes >= 1.33 with runtime support — they map UID 0 inside
     build containers to a high UID on the node. Your cluster is
     Kubernetes \<version\>; this \<is/is not\> supported. Other options:
     **Kata** (lightweight VM, needs a RuntimeClass) and **Privileged**
     (escape hatch, full node access)."* The admin can change the default
     later on the Harness page.

## Step 4: Generate `values.yaml`

Write the answers to a file. Default: `agenthive-values.yaml` in the
user's current directory. Ask before overwriting an existing file. Include
only keys that differ from `charts/agenthive/values.yaml`'s defaults. That
file's comments document every key.

`auth.mode` is required and has no default: the chart refuses to render
without it. Accepted values: `none` (no login, everyone is admin),
`local` (built-in accounts with bcrypt htpasswd), `oidc` (built-in OpenID
Connect, no proxy needed), or `proxy` (JWT or shared-secret from an
authenticating proxy). OIDC can also enable local accounts with
`auth.local.enabled: true`; this option is off by default. With this option,
an OIDC admin mapping is optional because local admins can administer the
installation. Local accounts bypass the identity provider's MFA, offboarding
and allowed groups/domains.
If the user chose `local`, add
`auth.local.adminUsers` and remind them to read the initial password from
`agenthive-initial-admin` after the install. If `oidc`, add the OIDC
config (see [docs/admin/sign-in.md](docs/admin/sign-in.md#oidc-mode) for
examples). If `proxy`, add the proxy config (see
[docs/admin/sign-in.md](docs/admin/sign-in.md) for examples). If `none`,
remind the user to keep AgentHive behind port-forward, a VPN or an
authenticating proxy
([docs/concepts/security-model.md](docs/concepts/security-model.md)).

Example with every option filled in; drop what the user didn't choose:

```yaml
auth:
  mode: none                    # "none", "local", "oidc", or "proxy"
  # For local mode, uncomment:
  # local:
  #   adminUsers: [admin]       # or a single string: adminUsers: admin
  # For local accounts alongside OIDC, uncomment (defaults to false):
  # local:
  #   enabled: true
  # For OIDC mode, uncomment:
  # oidc:
  #   issuerURL: https://sso.example.com/realms/x
  #   clientID: agenthive
  #   existingSecret: agenthive-oidc
  #   redirectURL: https://agenthive.example.com/api/auth/oidc/callback
  #   claims:
  #     groups: groups
  # For proxy mode, uncomment:
  # proxy:
  #   trust: jwt
  #   jwt:
  #     issuerURL: https://sso.example.com/realms/x
  #     audience: agenthive
  #     claims:
  #       subject: sub
  #       email: email
  #       groups: groups
  # adminGroups: [hive-admins]     # auth.adminGroups (shared with OIDC)
  # adminUsers: [alice@example.com] # auth.adminUsers (shared with OIDC)

image:                          # omit to use the chart's GHCR release image
  repository: registry.example.com/agenthive
  tag: v0.1.0
imagePullSecrets:
  - name: regcred

instanceDefaults:
  toolsDeliveryMode: copy       # image-volume only after checking cluster and node support below
  runtimeImage:                 # omit to use the chart's pinned GHCR release
    repository: registry.example.com/agent-runtime
    tag: v0.1.0
  toolsImage:                   # omit to use the chart's pinned GHCR release
    repository: registry.example.com/agent-tools
    tag: v0.1.0
  gatewayParentRefs:            # omit for Ingress-routed agent instances
    - name: main-gateway
      namespace: gateway-system
      sectionName: https

# Toolbox delivery defaults to copy. image-volume requires Kubernetes and
# a container runtime on each eligible node that support image volumes.
# Check the API server first; empty output means the volume was not retained:
# kubectl create --dry-run=server -f - -o jsonpath='{.spec.volumes[*].image.reference}' <<'EOF'
# apiVersion: v1
# kind: Pod
# metadata: {name: image-volume-check}
# spec:
#   containers:
#     - name: check
#       image: registry.k8s.io/pause:3.10
#       command: ["sleep", "3600"]
#       volumeMounts: [{name: probe, mountPath: /probe}]
#   volumes:
#     - name: probe
#       image: {reference: registry.k8s.io/pause:3.10}
# EOF
# The dry run cannot test each node's runtime; test one agent before setting
# toolsDeliveryMode: image-volume. Existing agents keep their saved mode.

savedConfigs:
  size: 5Gi
  storageClassName: ""          # "" = cluster default

# Exactly one of these two, or neither (port-forward only):
ingress:
  enabled: true
  className: nginx
  host: agenthive.example.com
  labels: {}
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
    nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
  tls:
    enabled: true
    secretName: agenthive-tls

httpRoute:
  enabled: false
  host: agenthive.example.com
  labels: {}
  annotations: {}
  parentRefs:
    - name: main-gateway
      namespace: gateway-system
      sectionName: https

# Optional, separate webhook hostname. Keep disabled unless requested.
webhooks:
  httpRoute:
    enabled: false
    host: hooks.example.com
    parentRefs:
      - name: public-gateway
        namespace: gateway-system
        sectionName: https

# Multi-user network isolation (only effective with auth.mode=local/proxy):
networkPolicy:
  mode: open                      # open, restricted, or restricted-cilium (first start only;
                                  # then Settings -> Network policy)
  # ingressFrom:                  # only needed with a restricted mode
  #   - namespaceSelector:
  #       matchLabels:
  #         kubernetes.io/metadata.name: ingress-nginx
  # ciliumGatewayIngress: auto    # "auto" (default) or "false"
```

`instanceDefaults.toolsDeliveryMode` defaults to `copy`. `image-volume` needs
support in the Kubernetes API server and the container runtime on each node
that can run agents. Before changing it, run the server dry run in [Toolbox
delivery for new agents](docs/admin/install.md#toolbox-delivery-for-new-agents):
if the output is empty, the API server did not keep the image volume. The dry
run cannot test node runtimes, so confirm the mode with one test agent first.
An agent's explicit choice wins, and existing agents keep their saved mode.

Validate the file before showing it to the user:

```sh
helm lint charts/agenthive -f agenthive-values.yaml
helm template agenthive charts/agenthive -n <namespace> -f agenthive-values.yaml > /dev/null
```

The chart's own checks fail the render, with a clear message, when the
image is unset, when both Ingress and HTTPRoute are enabled, or when
HTTPRoute is enabled without `parentRefs`. Fix the values file rather than
working around them.

## Step 5: Confirm

Show the user the full `values.yaml`, the exact `helm` command you'll run,
and a reminder that it creates a cluster-wide ClusterRole. Wait for an
explicit yes.

## Step 6: Install

```sh
kubectl create namespace <namespace> --dry-run=client -o yaml | kubectl apply -f -
# (now have the user create any pull Secret from question 2, then check it:)
kubectl -n <namespace> get secret <pull-secret-name>

helm upgrade --install <release> charts/agenthive \
  -n <namespace> -f agenthive-values.yaml --wait --timeout 5m
```

## Step 7: Verify

Don't report success until all of these pass:

```sh
kubectl -n <namespace> rollout status deploy/agenthive
kubectl -n <namespace> get pod -l app=agenthive
kubectl -n <namespace> get pvc agenthive-saved-configs     # Bound

# Health check through the Service, independent of Ingress/HTTPRoute
kubectl -n <namespace> port-forward svc/agenthive 18080:80 &
curl -fsS http://127.0.0.1:18080/healthz
curl -fsS http://127.0.0.1:18080/api/instances    # JSON list, [] on a fresh install
kill %1
kubectl get crd agentinstances.agenthive.io                # installed by the chart
kubectl -n <namespace> get agentinstances                  # "No resources found" on a fresh install
kubectl -n <namespace> logs deploy/agenthive | grep -i 'acquired lease'   # the controller is running
```

Then check the external route, if there is one:

- **Ingress:** `kubectl -n <ns> get ingress agenthive` shows an ADDRESS.
  `curl -fsS https://<host>/healthz` works once DNS resolves.
- **HTTPRoute:** `kubectl -n <ns> get httproute agenthive -o
  jsonpath='{.status.parents[*].conditions}'` shows `Accepted=True` and
  `ResolvedRefs=True`. Then `curl -fsS https://<host>/healthz`.

If DNS doesn't resolve yet, say so. Don't treat that as an install failure.

Common failures:

| Symptom | Likely cause |
|---|---|
| `ImagePullBackOff` on the agenthive pod | Wrong image ref, or private registry without `imagePullSecrets` |
| Pod `Pending`, PVC `Pending` | No default StorageClass. Set `savedConfigs.storageClassName` |
| HTTPRoute `Accepted=False` / `NotAllowedByListeners` | Gateway listener doesn't allow routes from this namespace (`allowedRoutes`), or wrong `sectionName` |
| Ingress has no ADDRESS | Wrong `className`, or the controller isn't running |
| Browser shell disconnects after ~60s | Missing proxy timeout annotations (question 5) |
| `helm upgrade --install` fails on `CustomResourceDefinition` | The installing user can't create CRDs (Step 1) |
| Creating an instance never finishes (stays Provisioning, no steps) | The controller isn't running: check the pod log for the leader lease and for RBAC errors on `agentinstances` or `leases` |

## Step 8: Report back

Tell the user:

- The URL (or the port-forward command) and the namespace and release.
- Where the generated values file is. They'll need it for
  `helm upgrade --install ... -f <file>` later.
- What to do next in the UI: if no agent-tools image was set, add one on
  the **Harness** page first. If the chart pins no agent-runtime tag and
  none was set, set one there too (Toolbox tab → **Agent runtime**), or
  every create fails. Optionally review **Settings -> Routing**,
  then create a first instance.
- The access-control decision from question 6.
- How to uninstall: `helm uninstall <release> -n <namespace>`. Delete the
  agent instances from the UI first, because each one lives in its own
  namespace and Helm release that the uninstall doesn't remove. Each
  instance with buildkit enabled also has a `hive-<id>-build` namespace
  (buildkitd), each with k8s sandbox has a `hive-<id>-sandbox` namespace,
  and each with the registry has a `hive-<id>-registry` namespace (PSA
  `restricted`). The `agenthive-saved-configs` PVC is deleted with the
  release. Both CRDs (`agentinstances.agenthive.io` and
  `agentcapabilities.agenthive.io`) are kept on uninstall; delete them
  with `kubectl delete crd` once no records are left (see
  `docs/admin/uninstall.md`).

## Optional agent metrics

If the cluster already runs metrics-server and you want CPU and memory history in AgentHive, set `metrics.enabled: true` in the values file before installing. The default is off. Metrics need a dedicated persistent volume (10Gi default and documented minimum); `metrics.interval` defaults to `1m` and cannot be shorter. Set `metrics.storage.storageClassName` when the cluster's default StorageClass is not suitable. See [agent metrics installation](docs/admin/install.md#optional-agent-metrics) for sizing and RBAC details.
