# Design

## AgentHive in one picture

AgentHive turns a saved description of an agent into an isolated environment, then keeps its status and controls available through one web interface and REST API. Each agent has its own namespace and release; optional capabilities add tools or services only when selected.

![A client sends requests to AgentHive, which manages independent agent namespaces and optional capability services.](../images/design-overview.svg)

## Components

The AgentHive server is one Go process. It serves the web interface and REST API, validates changes, stores desired state, and runs the controller that applies it. The per-agent Helm chart is embedded in the server binary, so each apply uses the chart version shipped with that server.

An agent's workload uses the selected coding-agent image, a small runtime layer for starting and serving the agent, and an optional toolbox image with development tools. Persistent agents run as a Kubernetes StatefulSet; one-shot tasks run as a Kubernetes Job and retain their result. Optional capabilities can add a sidecar in the agent pod or a service in a separate namespace.

See [The harness](harness.md) for the runtime and toolbox layers, and [the security model](security-model.md) for isolation boundaries and remaining risks.

## From create request to running agent

1. A user submits an agent's type, repositories, credentials, storage, and enabled capabilities through the web interface or REST API.
2. The API validates the request and saves it as an `AgentInstance` custom resource with a request identifier. It can return while the apply continues.
3. The controller reads the saved intent, prepares the per-agent namespace and guardrails, applies attached credentials, and renders the embedded chart with the selected options.
4. Helm installs the release. Kubernetes starts the agent workload and any enabled capability workloads. The controller observes readiness and writes progress, errors, and phase to the resource's status; the interface follows that status.

Because the saved intent exists before cluster work starts, the controller can resume an unfinished change after a server restart. See [Agent lifecycle](agent-lifecycle.md) for request tracking, failure handling, edits, and restarts.

## Where state lives

AgentHive uses the Kubernetes API as its persistent control-plane store. `AgentInstance` resources hold desired configuration and observed status; related settings, capability definitions, credentials, and task records are stored in Kubernetes resources as appropriate. Agent workspaces and configuration use persistent volumes when configured, while task output is captured separately. Some caches and sessions exist only in server memory and are lost on restart.

Credential values are kept in Kubernetes Secrets and are write-only in the admin interface. Saved configurations and agent volumes can contain sensitive data too. For the full inventory, retention behavior, and backup boundaries, see [Storage](../reference/storage.md).

## Capabilities

The capability catalog describes optional additions to an agent's environment. Examples include a browser, an IDE, a remote BuildKit service, a private registry, or a scoped Kubernetes sandbox. Some additions run alongside the agent in its pod; others have a separate namespace and their own resource and network controls. The catalog validates requirements and incompatibilities before an apply.

Built-in capabilities are registered with AgentHive. The extension mechanism lets capability definitions contribute typed additions to the rendered workload, subject to the platform's validation and allowlists. Capabilities are not equivalent to a security boundary by themselves: review what an enabled agent can reach and what credentials it receives. See [The harness](harness.md#capabilities-opt-in-additions) for the catalog and [the security model](security-model.md) for its limits.

## Updates and restarts

Edits update the saved desired state and cause the controller to apply the change to the existing release. A healthy persistent agent pod is not replaced automatically when its template changes; AgentHive reports that a restart is pending so a live terminal session is not interrupted. A pod stuck on the old configuration can be replaced automatically. Separate capability workloads may update independently. See [Agent lifecycle](agent-lifecycle.md#2-changing-one-agent) for the detailed behavior.

## Design decisions

### One namespace per agent, identified by a random ID

AgentHive gives each agent an immutable random ID and derives its namespace and release identity from that ID, while the display name remains user-facing. This avoids collisions between users' names and prevents a chosen name from becoming a cluster object name. The namespace is the primary isolation boundary, reinforced by resource limits and network policies.

### The toolbox is a separate image

The agent runtime provides the basics needed to start the process and serve its terminal; the optional toolbox supplies development binaries. Keeping them separate lets administrators choose tools without rebuilding or replacing the vendor agent image, and the same toolbox can serve different agent types.

### No Docker socket in agent pods

Agents that need to build container images use a remote BuildKit service in a separate namespace. This avoids granting the agent direct access to a host Docker daemon through a mounted socket, while still making image builds an opt-in capability.

### Credentials are write-only in the interface

AgentHive stores credential values for use during apply, but does not return them to the admin interface after entry. This reduces accidental exposure through routine reads; cluster administrators and an agent that receives an attached credential can still access its value, so attachment remains a trust decision.

### Public hostnames are off by default

A new agent gets public hostnames for its interfaces only when someone asks
for them, and only if the installation has a domain and routing configured.
An admin can change that default so new agents get hostnames automatically.
Either way, reaching an agent from outside the cluster stays an explicit
choice for each installation, not something every agent has. See
[External URLs](../use/external-urls.md).
