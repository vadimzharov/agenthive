# Install in 5 minutes

This page gets AgentHive running on a Kubernetes cluster you control, with
sign-in turned on, and adds a second user. There are two ways to reach it:

- **Port-forward** (steps 1 and 2): nothing to set up, but only you can open
  it, from your own machine.
- **A hostname** ([Install with an Ingress and a hostname](#install-with-an-ingress-and-a-hostname)):
  needs an ingress controller, a DNS name and a TLS certificate, and gives
  everyone a normal `https://` address.

Both continue with the same sign-in and user steps. Network rules, other
sign-in modes and the rest of a production setup are in
[Install AgentHive](../admin/install.md).
Unfamiliar term? See the [Glossary](../reference/glossary.md).

## What you need

- **A Kubernetes cluster** where you may create namespaces, ClusterRoles
  and CustomResourceDefinitions, with nodes that run `linux/amd64` images.
  A test cluster is fine.
- **A default StorageClass**, so AgentHive can create persistent volumes.
  `kubectl get storageclass` shows one marked `(default)`.
- **`kubectl` and Helm 3** on your machine, pointed at that cluster.

## 1. Install the chart

```sh
helm install agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  -n agenthive --create-namespace \
  --set auth.mode=local
kubectl -n agenthive rollout status deploy/agenthive
```

`auth.mode=local` turns on AgentHive's built-in accounts, with a login
page. Without `--version`, Helm installs the latest release. The rollout
usually finishes in under a minute.

## 2. Open AgentHive

```sh
kubectl -n agenthive port-forward svc/agenthive 8080:80
```

Leave that running and open <http://localhost:8080>. Signing in needs
HTTPS or `localhost`, because the session cookie is only sent over a secure
connection, and browsers treat `localhost` as secure.

![The AgentHive sign-in page](../images/gs-login.png)

## Install with an Ingress and a hostname {#install-with-an-ingress-and-a-hostname}

Use this instead of steps 1 and 2 when people should reach AgentHive at an
address like `https://agenthive.example.com`. You need:

- **An ingress controller** in the cluster. `kubectl get ingressclass`
  lists its class name, for example `nginx`.
- **A DNS name** that points at that ingress controller.
- **A TLS certificate** for that name. Signing in requires HTTPS, so plain
  `http://` won't work. Use certificate files you already have, or let
  [cert-manager](https://cert-manager.io/) issue one (below).

Put the certificate in a Kubernetes Secret in the `agenthive` namespace:

```sh
kubectl create namespace agenthive
kubectl -n agenthive create secret tls agenthive-tls \
  --cert=agenthive.crt --key=agenthive.key
```

Write the settings to a `values.yaml` file. Replace the host and the
ingress class with yours:

```yaml
auth:
  mode: local
ingress:
  enabled: true
  className: nginx
  host: agenthive.example.com
  annotations:
    # ingress-nginx: keep terminal connections open, allow 50 MiB uploads
    nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-body-size: "50m"
  tls:
    enabled: true
    secretName: agenthive-tls
```

Install with it:

```sh
helm install agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  -n agenthive --create-namespace -f values.yaml
kubectl -n agenthive rollout status deploy/agenthive
```

Open `https://agenthive.example.com` (your host) and continue with step 3.

**With cert-manager**, skip the Secret: add your issuer as an annotation
(for example `cert-manager.io/cluster-issuer: letsencrypt`) under
`ingress.annotations`, keep `tls.secretName: agenthive-tls`, and
cert-manager creates the certificate in that Secret. Leave out the three
`nginx.ingress.kubernetes.io` annotations if your ingress controller isn't
ingress-nginx; other controllers have their own timeout and body-size
settings.

Agents can get their own addresses too, for their web UI or terminal. Set
that up later, with [External URLs](../use/external-urls.md). If your
cluster uses the Gateway API instead of Ingress, see
[Install AgentHive](../admin/install.md#install).

## 3. Sign in as the admin

On its first start, AgentHive creates an admin account named `admin` with
a random password. Read the password in another terminal:

```sh
kubectl -n agenthive get secret agenthive-initial-admin \
  -o jsonpath='{.data.password}' | base64 -d; echo
```

Sign in as `admin` with that password. The admin can see and manage
everything, including the fleet-wide **Settings** and **Harness** pages.

## 4. Add a user

Day-to-day work is better done as a regular user: a user sees only their
own agents, credentials and repositories (and what others share), and
can't change fleet-wide settings. Local accounts live in a Kubernetes
Secret, `agenthive-local-users`, in htpasswd format. To add a user named
`alice`:

```sh
# Start from the current users, so the admin isn't lost.
kubectl -n agenthive get secret agenthive-local-users \
  -o jsonpath='{.data.htpasswd}' | base64 -d > htpasswd

# Add alice with a bcrypt password hash.
htpasswd -nbB alice 'choose-a-password' >> htpasswd

kubectl -n agenthive create secret generic agenthive-local-users \
  --from-file=htpasswd=htpasswd --dry-run=client -o yaml | kubectl apply -f -
rm htpasswd
```

`htpasswd` comes with the Apache tools (`apache2-utils` on Debian and
Ubuntu, `httpd-tools` on Fedora; macOS has it built in). Without it, run it
from a container: `docker run --rm httpd:2.4-alpine htpasswd -nbB alice 'choose-a-password'`.

AgentHive notices the change within seconds, with no restart. Sign out
(the arrow next to your name in the sidebar) and sign in as `alice`. You'll
see an empty **Agents** page:

![The Agents page for a new user, with no agents yet](../images/gs-agents-empty.png)

[Sign-in setup](../admin/sign-in.md#local-accounts) covers changing
passwords, admin users and the other sign-in modes.

## Next

[Create your first agent](first-agent.md). Before anyone else uses this
install, read the [security model](../concepts/security-model.md), and set
up a proper install with [Install AgentHive](../admin/install.md).
