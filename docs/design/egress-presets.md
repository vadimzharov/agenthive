# Design note: egress presets, limiting where agents can connect

Status: **draft**, started with the maintainer on 2026-12-11 (tracking
issue #100). The core model and the capability guarantee are
**agreed**; D1–D5 were decided the same day, D6–D9 are still
**proposed**. The Cilium behavior was checked on k8s03 on
2026-12-11, and the npm question was settled the same day (A4). No code
exists yet.

**Conclusion so far:** admins define **egress presets**: named,
reusable lists of NetworkPolicy egress allow rules, stored as
`EgressPreset` objects. A fleet switch, **Agent egress: Open /
Restricted**, decides whether agents are restricted at all; when it's
Restricted, every agent gets a default-deny egress policy, the
connections its capabilities need, and its presets. Whatever presets say, every
capability the agent has keeps working: AgentHive writes the connections
a capability needs as separate allow policies, and presets can only
add access, never take it away. What a capability reaches *outside*
(websites in the browser, base images in a Docker build, workloads in
the sandbox) is governed by the presets like the agent's own traffic.

## Contents

- [Why this changed from the original issue](#why-this-changed-from-the-original-issue)
- [What NetworkPolicy can and can't do](#what-networkpolicy-can-and-cant-do)
- [The model](#the-model)
- [Capabilities always work](#capabilities-always-work)
- [Bypass paths](#bypass-paths)
- [The agent CLI cache](#the-agent-cli-cache)
- [The fleet switch, attaching and authoring](#the-fleet-switch-attaching-and-authoring)
- [Host-name rules (Cilium)](#host-name-rules-cilium)
- [Decisions](#decisions)
- [Later ideas](#later-ideas)
- [Open questions](#open-questions)
- [Verification](#verification)
- [Phasing](#phasing)

## Why this changed from the original issue

#100 was filed before #229, #258 and #765, and asked for three things:
document the default policies, add a Network Policies page with presets,
and edit presets on existing agents. Since then:

- **Ingress is solved at the fleet level.** The Settings page has a
  live network policy mode (open, restricted, restricted with Cilium)
  and ingress peers (#258). Each agent's exposed ports are derived from
  its definition and enabled surfaces (#765). Capability namespaces get
  ingress policies from their definition's `access.from`.
- **The defaults are documented** in `docs/admin/network.md` and
  `docs/reference/security.md`. The policy table in the issue body is
  out of date: `allow-buildkitd-from-same-namespace` and
  `allow-registry-from-same-namespace` no longer exist (buildkitd and
  the registry moved to their own namespaces).
- **Egress is still completely open.** An agent can connect to the
  internet, every service in the cluster, the Kubernetes API server and
  the cloud metadata address. The docs only advise admins to add their
  own egress policy.

So the feature is now about **egress**. Ingress stays the fleet setting
(D1).

## What NetworkPolicy can and can't do

These properties of standard `networking.k8s.io/v1` NetworkPolicy shape
everything below:

1. **Allow rules only, and they add up.** Once any policy with
   `policyTypes: [Egress]` selects a pod, that pod may connect only where
   the union of all such policies allows. Nothing can be subtracted.
2. **Consequence for the agent:** the moment it gets an egress policy,
   everything it needs and that isn't explicitly allowed breaks: DNS,
   its buildkitd, its registry, the Kubernetes API. AgentHive has to
   write those allowances itself.
3. **Consequence for presets:** one preset can only widen another. A
   preset an admin marks as required is a floor, not a ceiling: another
   attached preset can allow more.
4. **No host names.** Standard rules match IP blocks and pod/namespace
   selectors. "Only github.com and api.anthropic.com" needs a CNI
   feature such as Cilium's `toFQDNs` (D5).

Some CNIs have deny rules (Cilium `egressDeny`, the
`AdminNetworkPolicy` API). Presets never use them: a deny beats every
allow, so it would break the capability guarantee below.

## The model

### The `EgressPreset` object (agreed)

A namespaced custom resource in AgentHive's own namespace, next to
`AgentCapability` and `AgentDefinition`. Its rules are a plain list of
Kubernetes `NetworkPolicyEgressRule` objects, so anything a NetworkPolicy
can express, a preset can, and nothing else.

```yaml
apiVersion: agenthive.io/v1alpha1
kind: EgressPreset
metadata:
  name: internet-only
  namespace: agenthive
spec:
  displayName: Internet only
  description: Public internet; no private ranges, no cloud metadata.
  attach: required                  # required | default | optional (D3)
  egress:
    - to:
        - ipBlock:
            cidr: 0.0.0.0/0
            except:
              - 10.0.0.0/8
              - 172.16.0.0/12
              - 192.168.0.0/16
              - 169.254.0.0/16       # link-local, cloud metadata
              - 100.64.0.0/10        # carrier-grade NAT
        - ipBlock:
            cidr: ::/0
            except: [fc00::/7, fe80::/10]
---
apiVersion: agenthive.io/v1alpha1
kind: EgressPreset
metadata:
  name: litellm
  namespace: agenthive
spec:
  displayName: LLM gateway
  attach: optional
  egress:
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: litellm
      ports:
        - port: 4000
          protocol: TCP
```

An agent records the presets it uses by name, for example
`spec.egressPresets: [internet-only, litellm]` (exact field placement
settled in implementation, D6).

### What an agent gets

For an agent with the Docker build and k8s sandbox capabilities and the
two presets above, `hive-<id>` holds:

```
default-deny-egress              all pods, no egress rules
allow-egress-base                DNS → cluster DNS :53 UDP/TCP
                                 AgentHive :8443 (only with agenthive-access)
allow-egress-cap-buildkit        → hive-<id>-build buildkitd :1234
allow-egress-cap-registry        → hive-<id>-registry :5000
allow-egress-cap-k8s-sandbox     → kube-apiserver :6443, → hive-<id>-sandbox
allow-egress-preset-internet-only
allow-egress-preset-litellm
```

What that means for the agent: it still reaches github.com, the npm
registry and public LLM APIs (public IPs), the in-cluster LiteLLM, and
its own build services. It can no longer reach `169.254.169.254`, other
agents, node IPs or anything else internal. An internal git server,
Harbor mirror or npm mirror needs a preset of its own.

With the fleet switch on **Open** (the default), agents get no egress
policy at all and keep today's open egress (D2), so upgrading changes
nothing until an admin
switches to Restricted.

All objects carry `app.kubernetes.io/managed-by: agenthive`; preset
policies also carry the preset name as a label, so a detached or deleted
preset's policies are garbage-collected by label.

## Capabilities always work

**Agreed rule (2026-12-11):** whatever presets an agent has, every
capability it has keeps working. A preset can't break a capability.

Two properties make that hold:

- **Presets are allow-only** (see above). AgentHive refuses a preset
  that contains anything else.
- **Each capability's required access is its own policy**,
  `allow-egress-cap-<id>`, owned and reconciled by AgentHive, not merged
  into one system policy. The UI can say "required by Container
  registry" next to each rule, and it's obvious these can't be removed.

### Internal connections vs outside traffic (agreed)

A capability's network traffic is one of two kinds, and only the first
is guaranteed:

| Kind | Examples | Governed by |
|---|---|---|
| **Internal connections**: fixed destinations AgentHive knows exactly | agent → its buildkitd and registry; buildkitd → registry; agent → kube-apiserver (k8s-awareness, k8s-sandbox); agent → AgentHive API (agenthive-access); DNS | **Always allowed**, presets can't touch them |
| **Outside traffic**: destinations the user or agent picks | websites in the browser; buildkitd pulling `FROM` base images and running `RUN` steps; whatever the agent deploys in the sandbox; git clones; npm installs | **The agent's presets**, same as the agent's own traffic |

If outside traffic were always allowed, every capability would be a way
around the presets: the browser sidecar runs in the agent's own pod, and
NetworkPolicy can't tell two containers of one pod apart.

So with **Internet only**, an agent with Docker build can still build,
but `FROM registry.example.com/...` on an internal mirror fails until a
preset allows that registry. The UI should warn about this when a
restrictive preset is attached to an agent with such capabilities.

### Where capability requirements come from

| Source | Requirement | Format change needed |
|---|---|---|
| Core capabilities (buildkit, browser, terminal, toolbox) | Written in Go, as today | None |
| Extensions with `access.from` | Derived: `access.from: [agent, buildkit]` on the registry means the agent and buildkitd may connect to `hive-<id>-registry:5000`; `access.from: [agent]` on k8s-sandbox means the agent may connect to the sandbox namespace | None |
| Extensions that call something else | k8s-awareness needs the kube-apiserver but declares no network access today; a future Telegram capability (#189) needs `api.telegram.org` | **Yes**: a declared-egress field in `AgentCapability`, e.g. `agent.egress: [{to: kube-apiserver}]`; host names only on Cilium |
| Agent definitions | Claude Code, Codex and pi install their CLI from npm at init | None: the [agent CLI cache](#the-agent-cli-cache) makes it an internal connection (A4) |

The kube-apiserver is a special destination: under standard
NetworkPolicy it's an `ipBlock` of the `default/kubernetes` endpoints,
but on Cilium IP-block rules don't match host-network endpoints, so it
needs a CiliumNetworkPolicy with `toEntities: [kube-apiserver]`. The same
applies to host-network DNS such as NodeLocal DNSCache (`169.254.20.10`).
The k8s03 spike confirmed the kube-apiserver case on Cilium; see
[Spike results](#spike-results-k8s03-2026-12-11). Host-network DNS
wasn't present there and remains untested.

### Which namespaces presets apply to

Presets apply where **agent-controlled code** runs:

- `hive-<id>`: the agent pod (including its sidecars), task Jobs and
  the clone Job;
- `hive-<id>-sandbox`: workloads the agent creates;
- `hive-<id>-build`: buildkitd runs the agent's Dockerfile `RUN` steps.

They don't apply to namespaces running an **admin-defined extension
chart** (the registry, a future Telegram bot). Those get their egress
from the capability definition, and the admin is responsible for the
definition.

## Bypass paths

A restricted agent must not be able to step around its own presets:

| Path | Example | Closed by |
|---|---|---|
| Sandbox | `kubectl run curl --image=curlimages/curl -- curl 169.254.169.254` in `hive-<id>-sandbox` | Presets apply to the sandbox namespace |
| Docker build | `RUN curl http://169.254.169.254/...` in a Dockerfile | Presets apply to the build namespace |
| Child agents | an agent with agenthive-access creates a child without presets | Children inherit the parent's presets; they may add, never remove |
| Same pod | the browser sidecar visits an internal address | Same pod, same policy: nothing extra needed |

## The agent CLI cache

**Agreed (A4, 2026-12-11).** Claude Code, Codex and pi install their CLI
from npm in an init container. An init container shares the agent pod's
network policy, so under a strict preset (Deny all, or a host-name list
without npm) or with an internal npm mirror that a preset doesn't allow,
the agent would fail to start. To keep the agent type itself working
under any preset (rule A2), AgentHive runs a fleet-wide **CLI cache**
pod that *holds* the CLIs, instead of the agents reaching npm:

```
agent pod (init: CLI install) ──selector, :4873──▶ CLI cache pod (AgentHive's namespace)
                                                     │ its own egress, the admin's
                                                     ▼
                                       registry.npmjs.org, or the internal mirror
```

- **It holds, it doesn't proxy.** The pod serves only the packages agent
  definitions pin (`npm.package`, `version`, `integrity`) and their
  dependency closure, fetched ahead of time (when a definition is saved
  and at AgentHive startup). A pass-through proxy was rejected: an agent
  under Deny all could `npm install` anything through it, and request
  paths forwarded upstream are a channel around the presets.
- **Agents' npm registry is the cache's Service.** The allowance is a
  selector rule (works on Cilium, see the spike) in `allow-egress-base`,
  added only for definitions with an `npm` install.
- **The npm registry setting becomes the cache's upstream**: public npm
  by default, or the admin's internal mirror. The cache's own egress is
  the admin's, like an extension chart namespace; presets never apply to
  it.
- **A separate pod, not the AgentHive pod.** Serving the tarballs from
  AgentHive would require opening its API port to every agent; today
  only agents with **AgentHive access** can reach it.
- **Not for the agent's own work.** `npm install` in the repository the
  agent works on is outside traffic and follows the presets; an internal
  mirror for that still needs a preset.
- **Bonus:** task agents install the CLI on every run; from the cache
  that's fast and the same bytes every time, and it keeps working when
  the upstream is down or the cluster is air-gapped (once filled).

To check before implementation:

- Claude Code's `postinstall` (`install.cjs`) places a native binary.
  Confirm it comes from npm packages (optional dependencies) and isn't
  downloaded from elsewhere; otherwise holding npm packages isn't
  enough.
- Codex pulls platform-specific optional packages: the dependency
  closure must include the variants for the cluster's node architectures
  (linux x64 and arm64, musl and glibc as the base images need).

## The fleet switch, attaching and authoring

### The fleet switch (D2)

The **Network policy** tile on Settings, which already holds the ingress
mode and peers, gets a second setting: **Agent egress: Open /
Restricted**.

- **Open** (the default, and what upgrades get): no egress policies on
  any agent; the preset picker isn't shown in the create and edit
  dialogs.
- **Restricted**: every agent in the fleet gets `default-deny-egress`,
  `allow-egress-base`, its `allow-egress-cap-*` policies and its
  presets. An agent with no presets keeps only its internal connections.
- **Presets only ever add.** Restricting is the switch's job alone, so
  attaching a preset never takes access away. (The rejected alternative,
  "an agent's first preset restricts it", meant that attaching an LLM
  gateway preset to open an in-cluster service would cut the agent off
  from everything else.)
- **Switching to Restricted** shows a confirmation listing the agents
  that would keep only internal connections, so the admin creates the
  Required and Default presets first. It applies live, like the ingress
  mode today.
- **Unlike restricted ingress, it also applies under `auth.mode: none`.**
  Ingress restriction is about keeping users apart; egress restriction
  protects the cluster even with a single user.
- Agents that need open egress get an optional **Unrestricted** preset
  (`0.0.0.0/0`). On Cilium this still doesn't reach cluster pods or
  nodes (spike, T6b).

### Who writes and attaches presets (D3)

**Only admins write presets.** Owners choose from what the admin
offers, so Required presets are the floor and the union of all offered
presets is the ceiling of what an agent can reach. Each preset has an
**Attach** mode, effective while the switch is Restricted:

| Attach | Create dialog | Existing agents | Owner can remove it |
|---|---|---|---|
| **Required** | shown, locked | attached right away, live, after a confirmation listing the affected agents | no |
| **Default** | preselected | attached when the switch is turned to Restricted (they never had the choice) | yes |
| **Optional** | listed, unchecked | not attached | yes; owners add it themselves |

What an owner sees:

```
Egress   ☑ Internet only   (required by the admin)
         ☑ LLM gateway
         ☐ Internal git
         + always: internal connections for this agent's capabilities
```

Not in scope, possible later without changing the object: presets
offered only to some users (AgentHive has no user groups yet). Under
`auth.mode: none` every user is an admin.

### Writing presets (D4)

Admins edit the preset's `egress` rules as **YAML** (a list of
`NetworkPolicyEgressRule` objects), like the ingress peers editor on
Settings and capability definitions on the Harness page. A structured
form can come later on top of the same stored YAML.

- **Insert example** buttons: IP range, namespace, namespace + pods,
  host name (Cilium only, see below).
- **A readable summary** next to the editor and in the preset picker,
  one line per rule:
  ```
  → IP range 0.0.0.0/0, except 5 private ranges     all ports
  → namespace litellm                                 TCP 4000
  → github.com (host name, Cilium)                    TCP 443
  ```
- **Validation on save:** a server dry-run create of a real
  NetworkPolicy (as for ingress peers), plus AgentHive's own checks.
  - Refused: anything that isn't an allow rule; host names without
    Cilium.
  - Warned, saving still allowed: an IP range covering private addresses
    on Cilium ("won't reach in-cluster pods or nodes on Cilium; use a
    namespace or pod selector"); a peer matching agent namespaces
    (`hive-*`) or everything (`{}`); an empty `to` (all destinations).

## Host-name rules (Cilium)

**Decided (D5):** host names live in a separate `hosts` field, so
`egress` stays plain standard NetworkPolicy. They're designed now and
shown in the mockups, and built right after the standard core.

```yaml
spec:
  displayName: GitHub and Anthropic
  attach: optional
  egress: []                       # standard rules, any CNI
  hosts:                           # Cilium only
    - names: [github.com, "*.github.com", "*.githubusercontent.com", api.anthropic.com]
      ports: [443]
```

AgentHive renders `hosts` as a CiliumNetworkPolicy: a DNS rule to
kube-dns (`matchPattern: "*"`) plus `toFQDNs`, the shape that worked in
the spike (T7).

**The UI must make "Cilium only" explicit (maintainer, 2026-12-11)**,
wherever host names appear:

- **Preset editor:** the **Host names** block carries a *Cilium only*
  badge.
  - With the CiliumNetworkPolicy CRD present: enabled, with a line such
    as "Enforced by Cilium, detected on this cluster."
  - Without it: shown but disabled, with an explanation such as "Host
    names need Cilium. This cluster doesn't have it, so AgentHive can't
    enforce them. Use IP ranges or namespace and pod selectors instead,"
    and a docs link. The host-name example button is disabled with the
    same reason.
- **Saving** a preset with `hosts` on a cluster without Cilium is refused
  with the same explanation (the API returns it as the error message).
- **Presets list:** a *Cilium* badge on presets that use host names. If
  Cilium disappears later, the preset is marked **Invalid: host names
  need Cilium (not detected)**; its host rules stop applying, so agents
  lose that access rather than gain any, and it can't be newly attached.
- **Preset picker** (create and edit dialogs): host-name lines in the
  summary end in "(Cilium)"; an invalid preset is shown greyed out with
  the reason.
- **Settings, Network policy tile:** a status line, "Cilium detected:
  host-name rules available" or "Cilium not detected: host-name rules
  unavailable", next to the egress switch. The tile already knows this
  for the ingress mode (`ciliumAvailable`).

For the help text:

- Sites depend on other hosts: github.com also needs
  `codeload.github.com`, `objects.githubusercontent.com` and others, so
  wildcards matter; the seeded examples should get this right.
- Name rules only match connections the agent makes after a lookup; a
  connection to a raw IP stays blocked.

## Decisions

Agreed with the maintainer on 2026-12-11:

- **A1. `EgressPreset` objects** as the unit of configuration.
- **A2. Capabilities always work**: presets are allow-only, and each
  capability's internal connections are their own AgentHive-owned
  policy.
- **A3. The split between internal connections and outside traffic**:
  only internal connections are guaranteed; outside traffic follows the
  presets.
- **A4. An agent CLI cache that holds, not proxies**: a fleet pod serves
  only the pinned agent CLIs and their dependencies; agents reach it as
  an internal connection; the npm registry setting becomes its upstream.

Decided with the maintainer on 2026-12-11:

| # | Question | Decision |
|---|---|---|
| D1 | Scope | **Egress only.** Ingress stays the fleet setting; per-agent ingress rules would undo isolation between agents. Agent-to-agent traffic belongs to #103. If ingress presets are ever needed, they get their own `IngressPreset` kind. |
| D2 | What restricts an agent | **A fleet switch, Agent egress: Open / Restricted**, on the Settings Network policy tile, Open by default; presets only add. See [The fleet switch](#the-fleet-switch-d2). |
| D3 | Who decides | **Admins only write presets**, with **Required / Default / Optional** attach modes. See [Who writes and attaches presets](#who-writes-and-attaches-presets-d3). |
| D4 | Authoring | **YAML** with example buttons, a readable summary and AgentHive-specific warnings. See [Writing presets](#writing-presets-d4). |
| D5 | Host-name rules | **A separate Cilium-only `hosts` field**, designed now, built right after the core, with "Cilium only" explained everywhere it appears. See [Host-name rules](#host-name-rules-cilium). |

Proposed, waiting for the maintainer:

| # | Question | Proposal |
|---|---|---|
| D6 | Storage | `EgressPreset` CRD in AgentHive's namespace; built-ins (**Internet only**, **Deny all**) seeded like capabilities; agents store preset names. |
| D7 | Editing a preset | Applies live to every agent using it, after a confirmation listing those agents. No Update, no restart: NetworkPolicy changes take effect immediately. Same for marking a preset Required. |
| D8 | Bypass paths | Presets cover the sandbox and build namespaces; children inherit the parent's presets. |
| D9 | Where in the UI | A section on the Harness page next to agent definitions, capabilities and toolbox images, rather than a new sidebar item. |

## Later ideas

- **Strict DNS (Cilium).** DNS lookups to kube-dns are always allowed,
  so even under Deny all an agent can leak data in lookups such as
  `<data>.attacker.example`. On Cilium, the DNS rule could allow only the
  presets' host names plus cluster names (`*.cluster.local`). It would
  break anything that resolves other names, so it would be an opt-in,
  not part of D5.

## Open questions

None left from the 2026-12-11 session beyond D6–D9:

1. ~~**Internal npm mirror.**~~ Settled by A4, the
   [agent CLI cache](#the-agent-cli-cache).
2. ~~**Cilium behavior.**~~ Answered by the
   [k8s03 spike](#spike-results-k8s03-2026-12-11): the kube-apiserver
   needs a CiliumNetworkPolicy entity rule; everything else works with
   standard NetworkPolicy.

## Verification

### Spike results (k8s03, 2026-12-11) {#spike-results-k8s03-2026-12-11}

Run by hand with plain `kubectl`, outside AgentHive, so it wouldn't
disturb other tests on the cluster: a client pod in a throwaway
namespace, a `target` and a `foreign` pod in a second one, and TCP
connects (`nc -z`) from the client. Both namespaces were deleted
afterwards.

Cluster: Cilium 1.18 with kube-proxy replacement,
`policy-cidr-match-mode` unset (the default), a single node that is also
the control plane; kube-apiserver is a host-network static pod; DNS is
plain CoreDNS pods (no NodeLocal DNSCache).

The client got `default-deny-egress`, then the allowances step by step:

| # | Check | Policy | Result |
|---|---|---|---|
| T1 | DNS lookup | standard NP, selector `kube-system` / `k8s-app: kube-dns`, 53 UDP+TCP | works |
| T2a | kube-apiserver, by Service IP (`:443`) and endpoint IP (`:6443`) | standard NP, `ipBlock` = the endpoint IP `/32`, port 6443 | **blocked**, both |
| T2b | same | CiliumNetworkPolicy `toEntities: [kube-apiserver]`, port 6443 | works, both; the kubelet on the same node (`:10250`) stays blocked |
| T3 | `target` pod in another namespace | standard NP, namespace + pod selector, port 8080 | 8080 works, 9090 blocked |
| T4 | `foreign` pod, not allowed | none | blocked |
| T5 | github.com, registry.npmjs.org, example.com `:443` | **Internet only** (`0.0.0.0/0` except the private, link-local and CGNAT ranges) | works |
| T6 | node IP (kubelet), a LAN host outside the cluster (an internal registry), other pods | Internet only | all blocked |
| T6b | same as T6 | `0.0.0.0/0` with **no** `except` | node and pods **still blocked** |
| T7 | github.com allowed by name; registry.npmjs.org and example.com not | CiliumNetworkPolicy: DNS rule `matchPattern: "*"` to kube-dns + `toFQDNs: [{matchName: github.com}]` :443, next to the standard DNS policy from T1 | github.com works, the others blocked |

`169.254.169.254` was unreachable even without any policy (k8s03 has no
metadata service), so the metadata exception couldn't be tested there.

What this means for the design:

- **kube-apiserver needs the Cilium entity rule** (T2a/T2b). The
  capability allowance for k8s-awareness and k8s-sandbox is a standard
  `ipBlock` of the `default/kubernetes` endpoints (for CNIs that match
  node IPs) **plus** a CiliumNetworkPolicy `toEntities: [kube-apiserver]`
  when the CiliumNetworkPolicy CRD exists, the same pattern as the
  ingress entity policy today. Ports are the endpoint port (6443), not
  the Service port (443).
- **DNS and selector-based allowances work with standard NetworkPolicy**
  (T1, T3, T4). buildkitd, the registry, the sandbox namespace and
  AgentHive's API can all be selector rules. Host-network DNS
  (NodeLocal DNSCache) wasn't present and remains untested.
- **On Cilium, IP-block rules never reach cluster pods or nodes**, even
  `0.0.0.0/0` (T6b). So on Cilium a preset can't open another agent or a
  node by accident through an `ipBlock`, but it also can't allow an
  in-cluster service (an in-cluster LLM gateway) that way: presets must
  use namespace/pod selectors for in-cluster destinations. Other CNIs
  (Calico, for example) can match pod IPs with `ipBlock`; that was not
  tested. The preset editor should say "use a selector for in-cluster
  services".
- **Internet only blocks internal mirrors** (T6): an internal registry on
  the LAN was unreachable, as expected. Admins need a preset for each
  internal mirror, git server or registry.
- **FQDN rules work next to the standard DNS policy** (T7): the
  L4-only standard DNS allow didn't stop Cilium's DNS proxy from learning
  the names, so phase 2 can add FQDN presets without changing the
  phase-1 DNS allowance.

Not covered by the spike: real agents and capabilities (a Docker build
and push, `kubectl` in a real sandbox, the npm install at init, the
terminal and the browser). That's the release-testing row below, which
needs AgentHive instances on a free k8s03.

### Release-testing row

An agent with every capability and the **Deny all** preset (empty egress
list, so internal connections only). Every capability must still work.
This row is the executable form of rule A2.

## Phasing

To be confirmed once D6–D9 are decided:

1. ~~Spike on k8s03~~: done 2026-12-11, see [Spike results](#spike-results-k8s03-2026-12-11).
2. Mockups in `docs/design/100/`: the presets section and editor, the
   picker in the create and edit dialogs, the affected-agents
   confirmation, and an agent's combined egress view.
3. `EgressPreset` CRD, seeding, API, reconciliation of base, capability
   and preset policies in the agent, sandbox and build namespaces;
   inheritance for children.
4. The declared-egress field in capability definitions; k8s-awareness
   ported to it.
5. UI.
6. The agent CLI cache (A4), its own sub-issue; needed before strict
   presets (Deny all, host-name lists) can be used with Claude Code,
   Codex or pi.
7. Phase 2: Cilium FQDN rules.
