# Network isolation

AgentHive uses Kubernetes NetworkPolicies to control who can connect to an
agent. This page covers what's on by default, how to keep users' agents
apart, how to let only your proxy reach AgentHive, and what agents can
reach on their way out.

**NetworkPolicies need a CNI that enforces them.** NetworkPolicies are only
rules: your cluster's network plugin (CNI) applies them. Calico, Cilium,
kube-router and others do. Plain flannel doesn't, and then every policy on
this page silently does nothing. On such a cluster, agents can reach each
other's container registry and BuildKit daemon, which have no login of
their own: don't give users the Docker build or Container registry
capabilities there.

## What every agent gets

Every agent's namespace gets a default-deny **ingress** policy: nothing can
connect to the agent's pod except what an allow rule lets in. The allow
rule `allow-exposed-ports` admits the agent's UI ports (4096, 7681, 8080,
5800); who it admits them from depends on the setting below.

The Docker build and Container registry capabilities run in their own
namespaces (`hive-<id>-build`, `hive-<id>-registry`), and their policies
admit only this agent's pod (and, for the registry, its BuildKit daemon).
Other agents and namespaces can't reach them, on an enforcing CNI.

## Keep users' agents apart

`networkPolicy.exposedPorts` decides who can reach an agent's UI ports:

- **`open` (the default):** any pod in the cluster. The agent's password
  is the only barrier between users' agents.
- **`restricted`:** only the agent's own namespace, its sandbox namespace,
  AgentHive itself (for the terminal and browser tabs) and the peers you
  list in `networkPolicy.ingressFrom`. Another user's agent is refused. It
  takes effect only with `auth.mode` `local` or `proxy`; under `none`,
  AgentHive logs that it's ignored and keeps `open`.

With several users, use `restricted`. Set `ingressFrom` to where your
ingress controller or Gateway connects from, or agents' public hostnames
stop answering:

```yaml
networkPolicy:
  exposedPorts: restricted     # open (default) | restricted
  ingressFrom:                 # NetworkPolicy peers, as in a NetworkPolicy
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: ingress-nginx
  ciliumGatewayIngress: auto   # auto (default) | false
```

The policies apply to existing agents when AgentHive starts, and to new or
edited ones as they're applied. Switching back to `open` restores the open
rule on the next start.

### Cilium's Gateway API

Cilium's Gateway API proxy runs on the host network, so no
`namespaceSelector`, `podSelector` or `ipBlock` peer matches its traffic,
and in `restricted` mode agents' public hostnames time out. With
`ciliumGatewayIngress: auto` (the default), AgentHive checks at startup
whether Cilium's `CiliumNetworkPolicy` resource exists, and if so adds an
`allow-gateway-ingress` policy to each agent namespace (and each sandbox
namespace) that lets Cilium's ingress in.

With `false`, AgentHive gets no Cilium permissions and never touches Cilium
objects, and public hostnames through Cilium's Gateway break in
`restricted` mode. Policies left from an earlier `auto` run aren't removed
then; delete them with
`kubectl delete ciliumnetworkpolicies -A -l app.kubernetes.io/managed-by=agenthive`.

In `open` mode the allow rule admits every source, so a Gateway works with
any CNI.

## Restrict who can reach AgentHive {#restrict-who-can-reach-agenthive}

With an authenticating proxy, you can make sure nothing bypasses it:
`auth.networkPolicy.enabled: true` works only with `auth.mode: proxy` and adds a NetworkPolicy on AgentHive's own
pod that admits only the peers in `auth.networkPolicy.from` (standard
NetworkPolicy peers; a `namespaceSelector` and a `podSelector` in the same
entry mean "these pods in those namespaces"). An empty `from` would block
everything, so the chart refuses it. The chart also rejects this setting
with `auth.mode: local` or `none`; remove it or set it to `false` before
upgrading an installation in either mode.

```yaml
auth:
  networkPolicy:
    enabled: true
    from:
      - namespaceSelector:
          matchLabels:
            kubernetes.io/metadata.name: oauth2-proxy
```

Things to know:

- **HTTPS uses the same allowed peers.** When internal TLS is enabled, this
  policy allows the same peers to reach port `8443` as port `8080`.
- **Agents can't reach AgentHive's API** unless they have the
  **AgentHive access** capability. Its marked namespaces get HTTPS access
  on port `8443`; other agent pods and clients remain blocked unless they
  match a configured peer.
- **Health checks** come from the node. Cilium and Calico allow node-to-pod
  traffic by default, so they keep passing; check your CNI if it filters
  host traffic.
- **A host-network ingress or Gateway** (such as Cilium's Gateway API
  proxy) isn't matched by any standard peer, so this policy would block it.
  Allow the authenticating proxy's own pods instead (oauth2-proxy as the
  upstream), or leave this off.

## Outbound traffic is open

The policies above only control who can connect **to** agents. An agent
can connect **out** to anything its cluster's network allows: the internet,
other services in the cluster, the Kubernetes API server, your cloud's
metadata service. That's deliberate: agents need git remotes, package
registries and LLM APIs, and a safe allowlist for those depends on your
cluster and providers.

Consider adding your own egress NetworkPolicy, at least to block the cloud
metadata address (`169.254.169.254`) and the Kubernetes API server, so a
compromised agent can't easily reach cluster or cloud credentials. Any
credential you attach to an agent can be used wherever the agent can
connect; see the [security model](../concepts/security-model.md).
