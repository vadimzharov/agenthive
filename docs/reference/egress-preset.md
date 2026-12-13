# Egress preset reference

Egress presets are named, reusable lists of network egress rules that an admin
defines. When the agent egress switch is **Restricted**, each agent gets a
default-deny egress policy plus its capability requirements and its presets.
Presets only add access; they cannot remove what a capability needs.

This page documents the `EgressPreset` Kubernetes custom resource for
`kubectl apply` and GitOps workflows. For the API, see
[Egress presets API](../api/guides/administration-api.md#egress-presets)
and [Agent egress](../api/guides/administration-api.md#agent-egress).
For how egress works conceptually, see the [security model](../concepts/security-model.md).

## CRD fields

An `EgressPreset` lives in AgentHive's namespace (usually `agenthive`).

| Field | Required | Description |
|---|---|---|
| `apiVersion` | Yes | `agenthive.io/v1alpha1` |
| `kind` | Yes | `EgressPreset` |
| `metadata.name` | Yes | Lowercase name of letters, digits and dashes. Agents reference presets by this name. |
| `spec.displayName` | Yes | Human-readable name shown in the UI and API. |
| `spec.description` | No | Longer description of what the preset allows. |
| `spec.attach` | Yes | `required`, `default`, or `optional`. See [Attach modes](#attach-modes). |
| `spec.egress` | No | List of standard Kubernetes `NetworkPolicyEgressRule` objects. |
| `spec.hosts` | No | Cilium-only host name rules. See [Host name rules](#host-name-rules). |

### Attach modes

| Mode | Behavior |
|---|---|
| `required` | Attached to every agent automatically. Not stored on the agent; AgentHive computes it. Cannot be removed by the agent owner. |
| `default` | Preselected for new agents. Existing agents get it when the egress switch turns to **Restricted**. Owner can remove it. |
| `optional` | Listed for the owner to choose. Not attached automatically. |

### Egress rules

`spec.egress` is a list of standard Kubernetes `NetworkPolicyEgressRule`
objects. Each rule has `to` (destinations) and `ports` (allowed ports).

The `to` entries support three destination kinds:

- **IP blocks** (`ipBlock`): a CIDR range with optional `except` exclusions.
- **Namespace selectors** (`namespaceSelector`): pods in matching namespaces.
- **Pod selectors** (`podSelector`): specific pods within a namespace selector.

Example — allow the public internet except private ranges:

```yaml
apiVersion: agenthive.io/v1alpha1
kind: EgressPreset
metadata:
  name: internet-only
  namespace: agenthive
spec:
  displayName: Internet only
  description: Public internet; no private ranges, no cloud metadata.
  attach: optional
  egress:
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

Example — allow an in-cluster service by namespace:

```yaml
apiVersion: agenthive.io/v1alpha1
kind: EgressPreset
metadata:
  name: litellm
  namespace: agenthive
spec:
  displayName: LLM gateway
  description: LiteLLM in the litellm namespace on TCP 4000.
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

### Host name rules

`spec.hosts` is a Cilium-only field for DNS-based destination matching.
Each entry has `names` (host names, with `*.` prefix for wildcards) and
`ports` (protocol and port). Host name rules require Cilium; saving a
preset with `hosts` on a cluster without Cilium returns `422`.

```yaml
spec:
  hosts:
    - names:
        - github.com
        - "*.github.com"
        - "*.githubusercontent.com"
        - api.anthropic.com
      ports:
        - protocol: TCP
          port: 443
```

Host name rules only match connections the agent makes after a DNS lookup;
connections to raw IP addresses are not affected. A preset may have at most
16 host groups, 32 ports per group and 128 names in total; each port is a
single port (no ranges). Names are lowercase letters, digits, hyphens and
dots; a leading `*.` matches exactly one label (`*.example.com` matches
`api.example.com`, not `a.b.example.com`), and IP addresses are not
accepted. If AgentHive hasn't yet found out whether Cilium is installed, a
save with host names returns `503`; retry after a minute.

### Built-in presets

AgentHive seeds two built-in presets:

- **Internet only** (`internet-only`): `0.0.0.0/0` and `::/0` except
  private, link-local, and carrier-grade NAT ranges. Attached as `optional`.
- **Unrestricted** (`unrestricted`): `0.0.0.0/0` and `::/0` with no
  exceptions. Attached as `optional`.

On Cilium, `unrestricted` still does not reach cluster pods or nodes
because Cilium's policy engine does not match node IPs with `ipBlock`
rules. Use namespace or pod selectors for in-cluster destinations on Cilium.

### Usage tracking

The API response includes usage fields that show where a preset is in use:

| Field | Meaning |
|---|---|
| `usedBy` | Agents that explicitly chose this preset. Required presets are not listed here. |
| `usedByBuildEgress` | Agents whose build namespace selects this preset. |
| `usedByChildrenLists` | Agents that allow this preset for children created through AgentHive access. |
| `usedBySettings` | Fleet settings that select this preset. |

Deleting a preset that is in use returns `409` with the list of references
(`agents`, `buildEgress`, `childrenLists`, `fleetDefault`).

### Validation and warnings

Creating or updating a preset validates the rules by creating a real
Kubernetes NetworkPolicy. AgentHive also performs its own checks:

- **Rejected**: rules Kubernetes itself rejects, invalid host names or
  ports, and host names without Cilium.
- **Warning** (save still allowed): IP ranges that include private ranges
  on Cilium (they never match cluster pods or nodes there), namespace
  selectors that can include `hive-*` agent namespaces, a peer that selects
  every pod in every namespace, an empty `to` list or empty peer (every
  destination), and very broad wildcards such as `*.com`.

The `EgressPresetResponse` wraps the preset with a `warnings` array
containing any validation messages.

### Previewing changes

Before saving a preset, `POST /api/egress-presets/{name}/preview` shows
which agents would be affected and how their policies would change
(`policiesAdded`, `policiesRemoved` per agent). It also returns
validation `warnings`.

### Resetting built-in presets

`POST /api/egress-presets/{name}/reset` restores a built-in preset to its
original contents. Returns `404` for non-built-in presets.

## Applying presets with kubectl

Create or update a preset:

```sh
kubectl apply -f - <<'EOF'
apiVersion: agenthive.io/v1alpha1
kind: EgressPreset
metadata:
  name: internal-git
  namespace: agenthive
spec:
  displayName: Internal Git server
  description: Git server in the dev namespace on TCP 443.
  attach: optional
  egress:
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: dev
          podSelector:
            matchLabels:
              app: gitlab
      ports:
        - port: 443
          protocol: TCP
EOF
```

List presets:

```sh
kubectl get egresspresets -n agenthive -o wide
```

Export all presets for backup:

```sh
kubectl get egresspresets -n agenthive -o yaml
```
