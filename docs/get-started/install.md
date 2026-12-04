# Install in 5 minutes

This page gets AgentHive running on a Kubernetes cluster you control, with
sign-in turned on, and adds a second user. It skips everything a shared
install needs (a hostname, HTTPS, network rules) by reaching AgentHive
through `kubectl port-forward` from your own machine. When you're ready to
let other people in, follow [Install AgentHive](../admin/install.md)
instead.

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
