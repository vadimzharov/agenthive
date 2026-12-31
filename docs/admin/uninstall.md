# Uninstall AgentHive

Uninstalling AgentHive doesn't remove your agents. Delete them first, while
AgentHive can still clean up after them.

**Want to keep something?** [Back up AgentHive](backup-and-restore.md) and the
[agents](../use/agent-page.md#back-up-an-agent) first.

## 1. Delete the agents

Delete every agent in the UI, and wait until they're gone from the list. Each one
has its own namespace and Helm release.

## 2. Uninstall the chart

```sh
helm uninstall agenthive -n agenthive
```

## 3. Clean up what stays behind

The `agenthive-saved-configs` PVC is removed with the release; the backing PV
outcome depends on its reclaim policy. AgentHive's CRDs (`agentinstances`,
`agentcapabilities`, `agentdefinitions`, `agenttemplates`, `agentwebhooks`,
`teams` and `egresspresets`, all
`.agenthive.io`) are **kept** (`helm.sh/resource-policy: keep`). Agents you didn't
delete keep running with nothing managing them. The [Storage
reference](../reference/storage.md) lists everything that can remain.

Remove the CRDs only when no agent records are left:

```sh
kubectl get agentinstances -A        # should be empty
kubectl delete crd agentinstances.agenthive.io
```

## If an agent record is left behind

An `AgentInstance` left behind keeps its `agenthive.io/teardown` finalizer, which
only AgentHive removes, so deleting the CRD (or the namespace) would hang on it.
Either reinstall AgentHive and delete the agent properly, or drop the finalizer.
Dropping it deletes only the record, not the agent's `hive-<id>` namespace, which
you then delete yourself:

```sh
kubectl -n agenthive patch agentinstance <id> --type merge -p '{"metadata":{"finalizers":null}}'
```

## If deleting the namespace hangs

The capability definitions (`AgentCapability` objects in AgentHive's namespace)
have a finalizer too, `agenthive.io/in-use`, which AgentHive removes only while it
runs and no agent uses the capability. After `helm uninstall` nothing removes it,
so deleting AgentHive's namespace or the `agentcapabilities.agenthive.io` CRD
hangs. Once the agents are gone, clear it first:

```sh
kubectl -n agenthive get agentcapabilities -o name | \
  xargs -r -I{} kubectl -n agenthive patch {} --type merge -p '{"metadata":{"finalizers":null}}'
kubectl delete namespace agenthive
kubectl delete crd agentcapabilities.agenthive.io
```
