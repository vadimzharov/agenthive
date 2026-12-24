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

## Permission sets

Administrators can define named permission sets in **Settings → Sandbox
permissions**. Each set grants specific Kubernetes API groups, resources and
verbs in the agent's sandbox namespace. When enabling the Kubernetes sandbox
for an agent, select the sets it needs and review their rules in the form.
The default sandbox permissions remain in place; selected sets add permissions.
Changes apply to attached sandboxes without restarting the agent. Removing the
last set removes its managed Roles and bindings. Permission sets cannot grant
wildcards, RBAC API access, or `bind`, `escalate` or `impersonate` verbs.

CRD resources such as Gateway API HTTPRoutes can be included when installed.
An HTTPRoute permission only authorizes the Kubernetes object operation; a
Gateway, listener and routing policy are still needed for traffic to flow.

## See also

- [The security model](../../concepts/security-model.md): sandbox security
- [The security reference](../../reference/security.md): Kubernetes
  isolation and RBAC
