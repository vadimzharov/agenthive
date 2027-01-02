# Network isolation

AgentHive uses Kubernetes NetworkPolicies to control who can connect to an
agent. This page covers what's on by default, how to keep users' agents
apart, how to let only your proxy reach AgentHive, and what agents can
reach on their way out.

Use **Ask helper** on this page or in the egress preset editor for help with
the current network settings.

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

The **Ingress** card on the **Network** page controls which sources can
reach agent UI ports. Click **Review and save** to apply a change across agent, sandbox and
capability namespaces. It does not require an AgentHive
restart.

![The Network page's Ingress card](../images/network-ingress.png)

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
hostnames will stop answering. Saving the list updates existing agent,
sandbox, and capability namespaces immediately. Existing namespaces are
also reconciled on AgentHive startup after an upgrade.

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
  site over HTTPS on port `8443`. Their namespaces are marked separately,
  and the capability gives them no API key.
- **Health checks** come from the node. Cilium and Calico allow node-to-pod
  traffic by default, so they keep passing; check your CNI if it filters
  host traffic.
- **A host-network ingress or Gateway** (such as Cilium's Gateway API
  proxy) isn't matched by any standard peer, so this policy would block it.
  Allow the authenticating proxy's own pods instead (oauth2-proxy as the
  upstream), or leave this off.

**Dedicated webhook route.** When `webhooks.httpRoute.enabled` or
`webhooks.ingress.enabled` is set, the chart adds a separate ingress rule
for TCP 8090 without a source selector. This deliberate exception lets a
host-network Gateway reach the isolated webhook listener even though
standard NetworkPolicy peers cannot select it. The listener uses the same
request ID, audit and auth-mode checks as the main endpoint, and serves
only the signature-authenticated `POST /hooks/{id}` handler. The Gateway
to Service hop is plain HTTP; terminate public HTTPS at the Gateway or
Ingress and keep the cluster network trusted.

## Agent egress presets

The **Network** page (admins only) controls both ingress and the fleet-wide
egress policy. By default, AgentHive does not restrict outbound traffic:
agents can connect anywhere their cluster network allows. The **Agent
egress** switch on the **Network** page changes that.

![The Network page: a preview of Restricted egress, with lines that change tagged "was allowed"](../images/network-diagram.png)

The diagram at the top summarizes who can connect to a new agent and where it
can connect with the current settings. Changing ingress, egress or a preset's
**Attach** mode previews the combined unsaved settings. **Review and save**
shows affected agents, Default presets that will be added and warnings before
saving all three settings together. **Discard** restores the saved values.
Editing a preset's rules still has its own save button.

The diagram describes what AgentHive's rules allow, not a connection test.
Blocked access is only blocked when the cluster's network plugin enforces
NetworkPolicies. Select a line to see its explanation and the policy rules
behind it.

### Agent egress: Open and Restricted

The **Agent egress** toggle has two modes:

- **Open** (the default): no egress policies on any agent. Agents can
  connect out to anything their cluster's network allows, including the
  internet, other services in the cluster, the Kubernetes API server, and
  your cloud's metadata service. Presets are kept but not applied, and
  owners do not see a preset picker in the create and edit dialogs.

- **Restricted**: every agent gets a default-deny egress policy, DNS
  access, the connections its capabilities need, and its egress presets.
  An agent with no presets keeps only its internal connections.

To give every agent internet access and nothing else outside its own features,
switch to **Restricted** and set the [Attach mode](#attach-modes) of the
built-in **Internet only** preset to **Required**. You don't need to edit the
agents.

Claude Code, Codex CLI, and pi definitions normally install their pinned npm
package when the agent starts. Under **Restricted**, select an egress preset
that allows the configured npm registry. An administrator can instead build
and apply a digest-pinned image override from the [Images page](images.md#agent-images);
the CLI then comes from the image and does not need npm access at startup.

Under **Restricted**, the agent namespace (`hive-<id>`) and the sandbox
namespace (`hive-<id>-sandbox`) receive the same egress rules: default-deny,
DNS, same-namespace traffic, capability internal connections, and the agent's
presets.

### Capabilities keep their internal connections

Whatever presets an agent has, every capability it has keeps working.
AgentHive writes each capability's required connections as separate allow
policies that presets cannot remove. These **internal connections** are
fixed destinations AgentHive knows exactly:

- DNS (cluster DNS on port 53 UDP/TCP)
- Agent to its buildkitd (TCP 1234, when Docker build is enabled)
- Agent to its container registry (TCP 5000, when Container registry is enabled)
- Agent to kube-apiserver (TCP 6443, when k8s-sandbox is enabled)
- Agent to AgentHive API (TCP 8080, when AgentHive access is enabled)
- Agent to its sandbox namespace (when k8s-sandbox is enabled)

A capability's **outside traffic** -- destinations the agent or user picks,
such as websites in the browser, `FROM` base images in a Docker build, or
workloads the agent deploys in the sandbox -- is governed by the presets
like the agent's own traffic.

### Built-in presets

AgentHive seeds two built-in presets:

- **Internet only** (attach: Optional): allows `0.0.0.0/0` and `::/0`
  except private ranges (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`),
  link-local (`169.254.0.0/16`), and carrier-grade NAT (`100.64.0.0/10`).
  This reaches public internet services while blocking internal addresses,
  cloud metadata, and other agents.

- **Unrestricted** (attach: Optional): allows `0.0.0.0/0` and `::/0`
  with no exceptions. On Cilium this still does not reach cluster pods
  or nodes (use a namespace or pod selector for in-cluster services).

Unchanged built-in presets update with AgentHive. An admin-edited preset
shows **Newer built-in available** with a **Reset to built-in** button.

### Attach modes

Each preset has an **Attach mode**, effective while the switch is
Restricted:

| Attach | What it does |
|---|---|
| **Required** | Every agent receives this preset; owners can't remove it. Making a preset Required attaches it to every existing agent immediately. |
| **Default** | New agents start with this preset selected; owners can remove it. When egress is switched to Restricted, existing agents without any preset also get the Default presets. |
| **Optional** | Owners can choose whether to add this preset. Not attached to existing agents automatically. |

Required presets are applied by AgentHive, not stored on the agent. Making
a preset Required reaches every agent without rewriting them; making it
Optional again removes it from agents that did not choose it themselves.

### Writing rules

Admins write preset rules as YAML (a list of Kubernetes
`NetworkPolicyEgressRule` objects). The preset editor provides example
buttons for common patterns:

- **IP range**: an `ipBlock` with a CIDR and optional `except` list
- **Namespace**: a `namespaceSelector` matching pods in a namespace
- **Namespace + pods**: a `namespaceSelector` combined with a `podSelector`

**Attach mode** in the editor sets who gets the preset: **Required** means every
agent, and owners can't remove it; **Default** means new agents start with it,
and owners can remove it; **Optional** means owners choose it. See
[Attach modes](#attach-modes).

Example: allowing an in-cluster LLM gateway:

```yaml
- to:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: litellm
  ports:
    - port: 4000
      protocol: TCP
```

Example: allowing public internet except private ranges (same as the
**Internet only** built-in):

```yaml
- to:
    - ipBlock:
        cidr: 0.0.0.0/0
        except:
          - 10.0.0.0/8
          - 172.16.0.0/12
          - 192.168.0.0/16
          - 169.254.0.0/16
          - 100.64.0.0/10
    - ipBlock:
        cidr: ::/0
        except:
          - fc00::/7
          - fe80::/10
```

On Cilium, IP-block rules never reach cluster pods or nodes -- use a
namespace or pod selector for in-cluster services.

### Live apply and per-agent status

Saving a preset, or changing its Attach mode, applies to the affected
agents immediately, after a confirmation listing them and the changes.
No agent restart is needed. If applying fails for an agent, the agent's
status shows the failure and AgentHive keeps retrying it in the background.

When only presets change in an agent edit, **Save** applies them
immediately with no restart.

### Cilium specifics

**Host-name rules** are available when Cilium is detected (the
CiliumNetworkPolicy CRD is installed). The preset editor has a separate
**Host names** block (YAML) for Cilium-only rules:

```yaml
- names: [github.com, "*.github.com", "*.githubusercontent.com", api.anthropic.com]
  ports:
    - protocol: TCP
      port: 443
```

Wildcard entries use `*.` prefix; one leading `*.` matches exactly one
label (`api.example.com` matches `*.example.com`, but not
`a.b.example.com` and not `example.com`). Host names must use lowercase
letters, digits, and hyphens; at most 32 names per group,
16 groups per preset, 128 names total.

On a cluster without Cilium, host-name rules are refused on save and the
preset editor shows them as unavailable. If Cilium is removed after a preset with host names is saved, the preset
is marked **Invalid: host names need Cilium (not detected)**; its host
rules stop applying, and it cannot be newly attached.

The **Network** page shows a Cilium detection status line next to the
egress switch.

### Egress proxy

The egress proxy gives agents one way out to the internet: web traffic and
Git, also over SSH, go through AgentHive's own proxy. The proxy logs every
host an agent connects to and refuses private addresses, and the network rules
block the direct way. It works with agent egress **Open** and **Restricted**.

**What it doesn't do.** The proxy allows any public host and doesn't look into
encrypted connections, so an agent can still send data out through it. It
carries web traffic and Git only: databases and other programs that don't use
proxy settings need an egress preset.

The proxy must be [installed](install.md#optional-egress-proxy) first.
Installing it changes nothing for agents until you choose a mode in the
**Egress proxy** card on the **Network** page:

![The Egress proxy card with Default selected, two running pods and one agent on the proxy](../images/network-egress-proxy.png)

| Mode | What it does |
|---|---|
| **Off** | No agent uses the proxy. This is the default. |
| **Optional** | Owners can turn the proxy on for an agent. New agents start without it. |
| **Default** | New agents start with the proxy on, and without presets that open the internet directly. Owners can change both. |
| **Required** | Every agent uses the proxy. Presets that open the internet directly can't be used. |

The card also shows whether the proxy is running and how many agents use it.

**Existing agents switch when they restart.** Until then they keep their
current access, and the card lists them. **Review and save** tells you before
you save which agents will switch, and warns about agents that would lose
their model or their internet access. Typical case: the model runs at a
private address, which the proxy refuses. Add a preset that opens this address
before you restart the agent.

**If the proxy stops, agents that use it have no internet access**, usually
including their model, until it runs again. AgentHive never falls back to
direct connections.

#### Presets for agents on the proxy

For an agent on the proxy, an egress preset is an exception: its connections
go around the proxy and aren't logged. Use presets for private addresses and
for traffic that isn't web or Git.

A preset that opens the internet directly, like **Internet only** or
**Unrestricted**, lets the agent go around the proxy. Such presets are marked
**Around the proxy**. Under **Required** they're marked **Not with the proxy**
and don't apply, even if their attach mode is Required. Agents that have one
keep it, and it applies again if you change the mode.

Programs also need to know which names to connect to directly. Enter the host
names behind a preset's addresses in **Skip the proxy for** in the preset
editor (the `NO_PROXY` list). Agents with this preset then skip the proxy for
these names. Agents that already run get a changed list at their next restart.

### What egress presets don't stop

Egress presets control where the agent can initiate new connections. They
do not prevent:

- **Connections from outside to the agent** -- those are controlled by
  ingress policies (see [Keep users' agents apart](#keep-users-agents-apart)).
- **Pod image pulls** -- the kubelet pulls container images on the node,
  outside NetworkPolicy scope.
- **DNS lookups** -- DNS is always allowed so agents can resolve names.
  (On Cilium, strict DNS that limits lookups to preset host names is a
  later addition.)

### Sandbox egress guard

Agents with the **Kubernetes sandbox** capability have admin-level access
to their sandbox namespace, including the ability to create NetworkPolicies.
An agent could create an egress NetworkPolicy to bypass the Restricted
setting.

AgentHive prevents this with a Kubernetes `ValidatingAdmissionPolicy`
(requires Kubernetes 1.30+). When an agent's egress is Restricted, its
sandbox namespace is labelled `agenthive.io/egress-locked: "true"`. In
labelled namespaces, agents may only create ingress-only NetworkPolicies
(`policyTypes: ["Ingress"]`, no egress rules). AgentHive-managed policies
(labelled `app.kubernetes.io/managed-by: agenthive`) cannot be modified or
deleted by agents. CiliumNetworkPolicies and Calico network policies
(`crd.projectcalico.org`, `projectcalico.org`) are also blocked in locked
namespaces. The policy applies to all service accounts in `hive-*`
namespaces, so agents cannot bypass it by creating additional service
accounts. On clusters older than 1.30, a warning appears during
`helm upgrade`; avoid giving the Kubernetes sandbox capability to agents
that need Restricted egress. See the [security reference](../reference/security.md#network-policies)
for the full admission rule details.

When AgentHive switches an agent to Restricted, it also removes egress
rules from any unmanaged NetworkPolicies the agent previously created in
its sandbox namespace. Egress-only policies are deleted; policies with
both ingress and egress keep their ingress rules.

### Open connections

On Cilium, connections the new rules don't allow are cut within seconds;
with other network plugins, existing connections may continue until they
close.

## Agent backups {#agent-backups}

When someone backs up an agent, a short-lived helper pod in the agent's
namespace reads its volumes and uploads them to AgentHive's in-cluster HTTPS
port (`8443`). The helper pod carries the label
`agenthive.io/transfer: "true"`. For the time of the backup, AgentHive adds
a NetworkPolicy, `agenthive-backup-transfer`, in the agent's namespace. It
lets only the helper pods reach AgentHive's pods on `8443`, and DNS, and
nothing else. It removes the policy when the backup ends. Cilium applies
Kubernetes NetworkPolicies together with its own policies, so the same rule
works there.

With [`auth.networkPolicy.enabled`](#restrict-who-can-reach-agenthive), the
chart's policy for AgentHive accepts these helper pods on `8443` from
namespaces labelled `app.kubernetes.io/managed-by: agenthive`, the label every
agent namespace has.

If your own policies block the upload, or `tls.internal.enabled` is false,
the backup still works: after 30 seconds it copies the volumes through the
Kubernetes API instead, which is slower and loads the API server. To keep the
direct path, allow egress from pods labelled `agenthive.io/transfer: "true"`
in agent namespaces to the AgentHive pods on TCP `8443`, and to DNS.




## Chat service network access

When `chat.enabled` is true, the chat service accepts HTTPS connections from the AgentHive pod on port 8443. Its NetworkPolicy permits DNS and TCP 443 to addresses outside the private IPv4 ranges. The chat service has no public Service or ingress route. AgentHive reads the chat service Secret through the Kubernetes API to connect securely; it does not mount that Secret into its own pod. Do not expose the Secret values.
