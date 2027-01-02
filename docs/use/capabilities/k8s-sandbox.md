# Kubernetes sandbox

The Kubernetes sandbox capability grants the agent admin-level access to a
dedicated namespace (`hive-<id>-sandbox`) for deploying and testing
manifests. Access is scoped to exactly one namespace — nothing outside it
(other namespaces, cluster-scoped resources) is reachable.

## How to enable and configure

Add **Kubernetes sandbox** on the **Capabilities** step. This capability
requires admin privileges (it's gated for non-admin users by default; see
[field gating](../../admin/users-and-access.md#field-gating-for-non-admin-users)).

## How to use it

The agent reads the sandbox namespace from the `K8S_SANDBOX_NAMESPACE`
environment variable. Authentication is automatic: the agent container has
a service account token mounted at the standard Kubernetes path, so
`kubectl` works with zero flags. For example:

```sh
kubectl get pods -n "$K8S_SANDBOX_NAMESPACE"
```

**Want other people to open what the agent deploys?** See
[Put an app on a URL](../publish-an-app.md).

**What the agent can do**: full create/get/list/update/delete on
Deployments, Services, ConfigMaps, Secrets, PVCs, Jobs, CronJobs,
Ingresses, NetworkPolicies, and more within the sandbox namespace.

**What the agent can't do**: nothing outside the sandbox namespace.
`kubectl get pods -A` or `-n <other-namespace>` fails with Forbidden.
The `agenthive-sandbox` ClusterRole excludes `bind` and `escalate` on
ClusterRoles, so the agent can't escalate its own privileges.

A problem with something the agent deployed here, such as a crashing pod, doesn't
change the agent's own status.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent and task
- **Toolbox**: yes (`kubectl`, `helm`)
- **Role gating**: may be restricted to admins

## Security

- The sandbox namespace defaults to `restricted` Pod Security Admission
  (configurable to `baseline` fleet-wide).
- Namespace isolation is a defense, not an absolute barrier against escape.
- The sandbox has its own ResourceQuota (configurable fleet-wide): 10
  pods, 4 CPU requests, 8 Gi memory requests, 16 Gi memory limits, 50 Gi
  storage, 10 PVCs by default.
- The sandbox can reach the agent's namespace (`reachAgent: true`), so
  deployed workloads can communicate with the agent.
- Under **Restricted** egress, the sandbox namespace receives the same
  egress presets as the agent namespace. The capability's internal
  connections are always allowed: the agent to the kube-apiserver (TCP
  6443) and the agent to the sandbox namespace.
- **Sandbox egress guard:** when egress is Restricted, agents can only
  create ingress-only NetworkPolicies in their sandbox namespace
  (`policyTypes: ["Ingress"]`, no egress rules). AgentHive-managed
  policies cannot be modified or deleted. CiliumNetworkPolicies and
  Calico network policies are also blocked. On Kubernetes 1.30+, this is
  enforced by a `ValidatingAdmissionPolicy` that applies to all service
  accounts in `hive-*` namespaces. See the [security reference](../../reference/security.md#sandbox-egress-guard)
  for details. If a Helm chart ships an egress NetworkPolicy, disable it
  in the chart's values (many use `networkPolicy.enabled`).
- When AgentHive metrics are enabled, CPU and memory usage from all sandbox
  pods is summed into one Sandbox series on the agent's Metrics tab. Its limit
  line comes from the sandbox ResourceQuota; see [agent metrics](../agent-page.md#metrics).

## Fleet settings

Admins configure the sandbox namespace on the Harness page under
**Capabilities → Kubernetes sandbox → Fleet settings**:

- **Resource quota**: pods, CPU, memory, storage, PVCs
- **Namespace delete policy**: `delete` (removes the sandbox when the
  agent is deleted) or `retain` (keeps it)
- **Pod security standard**: `restricted` (default) or `baseline`

## Permission sets {#permission-sets}

The sandbox covers what most apps need. If your agent needs another kind of
resource, such as a Gateway API route or a custom resource, an admin can create a
**permission set** for it in
[**Settings → Sandbox permissions**](../../admin/settings.md#sandbox-permissions).

When you create or edit the agent, select the sets it needs under **Sandbox
permission sets**, below the capability list. Each set shows its API groups,
resources, verbs and resource names in a table; the core API group appears as
`core`, and unrestricted resource names appear as `any`. The **Review** step
lists the selected sets. They add to the default permissions, apply only in the
sandbox, and take effect without a restart.

## See also

- [The security model](../../concepts/security-model.md): sandbox security
- [The security reference](../../reference/security.md): Kubernetes
  isolation and RBAC
