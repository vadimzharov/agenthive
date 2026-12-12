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
rule `allow-exposed-ports` admits ports derived from the agent definition
and enabled capabilities. When a capability's port changes,
agents using it receive the new policy port the next time they are updated or
restarted, and when AgentHive next starts. Who can reach those ports depends
on the setting below.

The Docker build and Container registry capabilities run in their own
namespaces (`hive-<id>-build`, `hive-<id>-registry`), and their policies
admit only this agent's pod (and, for the registry, its BuildKit daemon).
Other agents and namespaces can't reach them, on an enforcing CNI.

## Keep users' agents apart

The **Network policy** tile on **Settings** controls which sources can
reach agent UI ports. The saved setting applies across agent, sandbox and
capability namespaces when you save it; it does not require an AgentHive
restart.

Choose one of three modes:

- **Open:** any pod in the cluster can reach the agent UI ports. The agent's
  password is the only barrier between users' agents.
- **Restricted:** only the agent's own namespace, its sandbox namespace,
  AgentHive itself (for terminal and browser tabs), and the peers listed in
  **Ingress peers** can reach those ports.
- **Restricted with Cilium:** the same restrictions, with Cilium's `ingress`
  entity allowed as well. Use this for a Cilium Gateway API proxy running on
  the host network: a standard Kubernetes NetworkPolicy peer cannot select
  that traffic. This mode is available when the CiliumNetworkPolicy CRD is
  installed.

With restricted modes, configure the ingress peers where your ingress
controller or Gateway connects from, or agents' public hostnames may stop
answering. Enter peers as a YAML or JSON list of Kubernetes
`NetworkPolicyPeer` objects. With no peers, the UI warns that public
hostnames will stop answering.

**With `auth.mode: none`, restrictions are ignored.** The saved mode and
peers remain visible, but the effective mode is open. Use `local`, `oidc` or
`proxy` authentication for restricted network policies to take effect.

The chart values `networkPolicy.mode` and `networkPolicy.ingressFrom` only
seed this setting: AgentHive stores it the first time it starts without a
stored setting (a new install, or the first start after upgrading from a
version before v0.7.2). From then on the stored setting wins, and later
changes to these chart values are ignored; AgentHive logs a line at startup
when they differ. Change the mode and peers on the Settings page.

v0.7.7 removed `networkPolicy.exposedPorts` and
`networkPolicy.ciliumGatewayIngress`. Their old defaults are ignored; any
other value stops the Helm upgrade, so delete both keys from your values
before upgrading. The stored network policy remains in effect. For a new install, use
`networkPolicy.mode` to seed the setting.

Leaving **Restricted with Cilium** removes AgentHive-managed Cilium
policies; policies that AgentHive does not manage are left alone. The chart
always grants the AgentHive controller the `cilium.io` permissions it needs
to create and clean up its own policies. On clusters without Cilium, those
permissions are unused.

### Cilium's Gateway API {#ciliums-gateway-api}

Cilium's Gateway API proxy runs on the host network, so standard Kubernetes
NetworkPolicy peers cannot select its traffic. Choose **Restricted with
Cilium** in Settings to allow Cilium's `ingress` entity while keeping other
sources restricted. This requires the CiliumNetworkPolicy CRD; see [Keep
users' agents apart](#keep-users-agents-apart) for the available modes and
chart initialization behavior.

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
- **Agents with the AgentHive docs capability** can read the documentation
  site over HTTPS on port `8443`. Their namespaces are marked separately;
  this does not give them API access. Both capabilities are allowed only
  when `auth.mode: proxy` and this network policy is enabled.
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

Claude Code, Codex and pi agents also download their CLI from the npm registry
when they start for the first time after an upgrade (and task agents on
every run), from `registry.npmjs.org` by default. If agents can't reach it,
set an internal mirror with the **npm registry** setting
(`PUT /api/settings/npm-registry`), or point the agent definition at an
image that already contains the CLI. Without registry access the pod stays
in `Init:Error` and the agent's status shows npm's error.

Consider adding your own egress NetworkPolicy, at least to block the cloud
metadata address (`169.254.169.254`) and the Kubernetes API server, so a
compromised agent can't easily reach cluster or cloud credentials. Any
credential you attach to an agent can be used wherever the agent can
connect; see the [security model](../concepts/security-model.md).
