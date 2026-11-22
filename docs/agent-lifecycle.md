# Agent lifecycle: install, change, update, restart

This guide describes how an agent moves from saved intent to a running workload, and how per-agent edits and fleet-wide changes reach it. The implementation references below point to the relevant code and chart templates.

## 1. Installation: one Helm release per agent

AgentHive stores each agent as an `AgentInstance` custom resource. Its controller applies that record to a namespace and installs or upgrades one `agenthive-instance` Helm release there. The chart is embedded in the AgentHive binary, so the binary version supplies the chart contents used for a later apply (`charts/embed.go`, `internal/helmutil/installer.go`, `internal/instances/reconcile.go`). The main namespace is `hive-<id>`; when the Kubernetes sandbox is enabled, it also uses `hive-<id>-sandbox` (`internal/instances/identity.go`). Today bundled BuildKit is a workload in the main namespace; see the [BuildKit namespace note](#buildkit-namespace-note) for the planned change in #281.

The render combines the agent's stored spec with current global render inputs: the runtime image; images and resources for enabled BuildKit, registry, code-server and browser capabilities; routing settings when the agent has a host; and built-in skills that render for enabled capabilities or managed agent config (`internal/instances/fingerprint.go`). Custom skills and credentials are resolved as part of applying the stored spec.

```mermaid
flowchart LR
    A[Create via UI or REST] --> B[Save AgentInstance spec]
    B --> C[Controller applies namespace, policies and credentials]
    C --> D[Embedded chart: Helm install/upgrade]
    D --> E[Agent and optional workloads]
    E --> F[Status: phase, steps, errors, renderedWith]
```

The API accepts the change and the controller reports progress and outcome in status. For an API client, follow `requestId` until it matches `observedRequestId`, or request a wait where supported (`internal/instances/reconcile.go`; [API: following a change](api.md#following-a-change)).

## 2. Changing one agent

An edit saves the merged spec and triggers a controller apply. The controller reapplies credentials and policies, renders current values, and runs Helm upgrade in the existing per-agent release (`internal/instances/provisioner.go`, `internal/instances/reconcile.go`). This updates the release in place; it does not replace the namespace or release.

The agent StatefulSet uses `OnDelete`: Helm can update its pod template without replacing the live agent pod. When that pod or a consumed Secret/ConfigMap is stale, the instance reports **Restart pending**. This avoids terminating a live terminal/tmux session during an ordinary save (`charts/agenthive-instance/templates/statefulset.yaml`, `internal/instances/restart.go`). A pod stuck on the old configuration may be replaced automatically after an apply; healthy pods are not (`internal/instances/reconcile.go`).

BuildKit and registry are separate Deployments with `Recreate` strategies. If an apply changes either Deployment's pod spec, Kubernetes replaces that workload immediately; this is independent of the agent pod's deferred restart (`charts/agenthive-instance/templates/buildkitd-deployment.yaml`, `registry-deployment.yaml`).

## 3. Global settings changes and drift

Changing a global Harness or routing setting does not continuously re-render existing agents. The controller acts on new requests, spec generations, failures, unfinished creates and deletions; it has no periodic re-render or drift correction (`internal/instances/reconcile.go`). A global change is therefore applied to a persistent agent when that agent is explicitly updated or edited and saved.

`updateAvailable` compares each persistent agent's last successful render fingerprint with the current chart and only the global input categories relevant to that agent. Thus a browser setting change is relevant to browser-enabled agents, not agents without that capability; routing matters only for agents with at least one host (`internal/instances/fingerprint.go`). The reason labels include:

- `instance chart changed`;
- `runtime image`;
- capability image or resource changes (`buildkit image/resources`, `registry image/resources`, `codeServer image/resources`, `browser image/resources`), only when that capability is enabled;
- `routing`, only when the agent has a host;
- `built-in skills`, only when applicable skills render;
- `rendered by an older AgentHive` when there is no prior fingerprint.

When current settings cannot be read for comparison, the API reports `could not compare (settings unavailable)` rather than guessing specific drift. Custom skill content has a separate `skillsOutdated` indicator; it is not one of the built-in-skill fingerprint reasons (`internal/instances/provisioner.go`, `internal/instances/fingerprint.go`). `updateAvailable` is computed from stored `status.renderedWith` and current inputs; inspect that status field directly on the AgentInstance resource when you need the raw hashes.

## 4. Upgrading AgentHive

Upgrading the AgentHive Helm release updates the control plane binary and the embedded chart, but does not automatically apply that chart to existing agent releases. Existing persistent agents keep running as they are until a client explicitly re-renders them. The list/detail API reports `updateAvailable` with `renderedBy`, `current` and `reasons` when the embedded chart or relevant global inputs differ (`internal/instances/types.go`, `internal/instances/provisioner.go`).

Use **Update** for one persistent agent, or **Update all** for outdated agents in scope. The API equivalents are `POST /api/instances/{id}/update` and `POST /api/instances/update-all`; `?restart=true` asks for a restart after successful apply. Update all runs sequentially, continues after errors and reports skipped entries (for example, provisioning, deleting or task-mode agents) (`internal/apiserver/handlers.go`).

Update re-renders the stored spec with the current embedded chart and settings. If the agent pod template or its consumed objects changed, it reports **Restart pending**; choose Restart (or Update with `restart=true`) when it is safe to end the live agent session. A capability Deployment whose own spec changes, such as BuildKit or registry, restarts immediately during the apply. An unrelated edit + Save also re-renders using current chart and settings, so it can apply pending updates as well.

For releases, the instance chart's `version` and `appVersion` equal the AgentHive app version (without the leading `v`); the release workflow validates this. Those fields are display/release metadata, not the update decision: a normalized content hash of the chart excludes `Chart.yaml`'s `version` and `appVersion`, so a version-only bump does not count as chart drift (`internal/instances/fingerprint.go`, `.github/workflows/release.yml`).

## 5. Restart vs Update vs edit

| Action | Re-renders the release? | Changes stored agent spec? | Restart behavior |
|---|---:|---:|---|
| **Restart** | No | No | Restarts stale workloads to pick up current pod templates and Secret/ConfigMap contents; with nothing pending, restarts the agent workload. It can end the live session. |
| **Update** | Yes, with current chart/settings | No | Leaves the agent pod running and reports Restart pending if it is stale. `restart=true` performs the normal restart after apply. |
| **Edit + Save** | Yes | Yes, for submitted fields | Same apply behavior as Update. Healthy agent pod changes wait for Restart; changed BuildKit/registry Deployment specs restart immediately. |

Restart's targets are determined from workload revisions and the Secret/ConfigMap objects each container consumes (`internal/instances/restart.go`).

## 6. Task-mode agents

Task mode is a one-shot Job, not a persistent agent StatefulSet. It does not report `updateAvailable` or Restart pending, and the Update operation rejects task-mode instances. Each new task create renders with the then-current chart and settings; an existing completed or running Job is not retroactively updated (`internal/instances/provisioner.go`, `internal/instances/fingerprint.go`, `charts/agenthive-instance/templates/task-job.yaml`).

## 7. Troubleshooting

- **`reconcileError` / API `applyError`:** inspect `GET /api/instances/{id}` (or the list) for `applyError`, `phase`, `steps`, `requestId` and `observedRequestId`. The controller records the failed step and retries with backoff; fix the cause with an edit or correct the dependency, then watch status until the request is observed (`internal/instances/reconcile.go`, `internal/instances/types.go`).
- **Restart pending seems stuck:** check the instance's `pendingReasons` and `restarting` fields, then inspect its pod and recent events in the Status/details view (`GET /api/instances/{id}/details`). The state is computed live from pod revisions and consumed Secret/ConfigMap write times, not a stored flag. If it is safe to interrupt the agent, call `POST /api/instances/{id}/restart`; wait for the workload to become ready (`internal/instances/restart.go`).
- **Inspect the render fingerprint:** the AgentHive REST response exposes the comparison as `updateAvailable` (`renderedBy`, `current`, `reasons`), not the raw fingerprint. To inspect raw `status.renderedWith`, query the Kubernetes API for the AgentInstance custom resource, for example: `kubectl -n agenthive get agentinstance <id> -o jsonpath='{.status.renderedWith}'`. The `<id>` is the instance ID, not its display name (`api/v1alpha1/agentinstance_types.go`).

## BuildKit namespace note

Today, bundled BuildKit runs in the agent's own `hive-<id>` namespace as a separate privileged Deployment (`charts/agenthive-instance/templates/buildkitd-deployment.yaml`, `internal/instances/namespace.go`). Issue #281 changes this design to rootless BuildKit in a separate `hive-<id>-build` namespace; that is planned behavior, not what the current code implements.
