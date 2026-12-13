# Glossary

AgentHive and Kubernetes terms used in the published guides, in one alphabetical list.

### Agent {#agent}
An agent is an isolated coding-agent environment that you create and manage in AgentHive. Choose persistent or task mode depending on whether you want to keep working in the same environment. See [Agents](../concepts/agents.md).

### Agent runtime {#agent-runtime}
The agent runtime is the small image that starts the coding agent and prepares its environment. It works with the toolbox image to provide the tools the agent needs. See [Create and edit an agent](../use/create-edit-agent.md#agent-tools-toolbox).

### API key {#api-key}
An API key lets an API client authenticate as a user without using the web sign-in flow. Treat it like a password and revoke it if it is exposed. See [Users and access](../admin/users-and-access.md#api-keys).

### Capability {#capability}
A capability adds an optional tool or service to an agent, such as a browser or Docker build support. Available capabilities depend on the Harness configuration and your access. See [Create and edit an agent](../use/create-edit-agent.md#step-3-capabilities).

### Capability catalog {#capabilities-catalog}
The capability catalog is the set of capability definitions available to agents, managed from the Harness page. Admins can configure which capabilities users can select. See [The Harness page](../admin/harness-page.md#capabilities-catalog).

### Kubernetes ConfigMap {#kubernetes-configmap}
A Kubernetes ConfigMap holds non-secret configuration for workloads. AgentHive uses Kubernetes ConfigMaps for configuration and credential metadata. See [Storage](storage.md#control-plane-namespace).

### Credential {#credential}
A credential is a saved secret or file that you can attach to agents, such as an SSH key or environment variables. Its value is not shown again after it is saved. See [Credentials, repositories and saved configs](../use/credentials.md).

### CustomResourceDefinition (CRD) {#customresourcedefinition-crd}
A CustomResourceDefinition (CRD) extends the Kubernetes API with a new resource type. AgentHive installs CRDs for its agent and capability records. See [Install AgentHive](../admin/install.md#install).

### Kubernetes Deployment {#kubernetes-deployment}
A Kubernetes Deployment manages a workload whose pods can be replaced as needed. AgentHive itself runs as a Deployment in its control-plane namespace. See [Install AgentHive](../admin/install.md#install).

### Egress preset {#egress-preset}
An egress preset is a named, reusable list of outbound network allow rules. Admins create presets on the Network page; agents attach presets under the fleet **Agent egress** setting. See [Agent egress presets](../admin/network.md#agent-egress-presets).

### Env bundle {#env-bundle}
An env bundle is a named set of environment variables that can be attached to an agent. Use one to provide settings or authentication values to tools running in the agent. See [Credentials, repositories and saved configs](../use/credentials.md#credentials).

### Field gating {#field-gating-for-non-admin-users}
Field gating is the set of switches an admin uses to decide which sensitive agent settings non-admin users may set, such as public hostnames, Docker build or the Kubernetes sandbox. See [Users and access](../admin/users-and-access.md#field-gating-for-non-admin-users).

### File credential {#file-credential}
A file credential stores a file for an agent to use, such as a configuration file or certificate. Attached files are mounted read-only inside the agent. See [Credentials, repositories and saved configs](../use/credentials.md#credentials).

### Fleet setting {#fleet-setting}
A fleet setting applies across agents rather than to just one agent. Admins manage these defaults and policies in Settings or on the Harness page. See [Settings](../admin/settings.md).

### Harness {#harness}
The harness is the collection of tools, capabilities and configuration that AgentHive uses to build an agent's working environment. See [The harness](../concepts/harness.md).

### Helm release {#helm-release}
A Helm release is an installed instance of a Helm chart, with its own name and configuration. AgentHive uses a release to manage its deployment and each agent's workload. See [Install AgentHive](../admin/install.md).

### Hive view {#hive-view}
The Hive view is a visual map of agents and their current phases. It helps you scan agent status and open an agent's page. See [Agents and the Hive view](../use/agents.md#hive-view).

### HTTPRoute {#httproute}
An HTTPRoute is a Kubernetes Gateway API resource that directs web traffic to a service. AgentHive can use it when the cluster provides Gateway API routing. See [Install AgentHive](../admin/install.md#install).

### Ingress {#ingress}
An Ingress is a Kubernetes resource for routing external HTTP or HTTPS traffic to services in the cluster. AgentHive can create one when ingress routing is configured. See [Install AgentHive](../admin/install.md#install).

### Kubernetes Job {#kubernetes-job}
A Kubernetes Job runs a workload to completion. AgentHive uses one for a task agent, which stops after its task finishes. See [Tasks](../use/tasks.md#task-agents).

### LLM gateway {#llm-gateway}
An LLM gateway is a service that provides access to language models, often with shared routing or credentials. AgentHive can configure an agent to use a gateway endpoint. See [Your first agent](../get-started/first-agent.md#1-save-the-gateway-admin).

### Namespace {#namespace}
A namespace is a Kubernetes boundary for grouping resources and applying access or security settings. AgentHive places each agent in its own namespace to isolate its resources. See [Security model](../concepts/security-model.md).

### NetworkPolicy {#networkpolicy}
A NetworkPolicy is a Kubernetes rule that controls which network connections can reach selected pods. AgentHive uses network policies to limit traffic between agents and other services. See [Network isolation](../admin/network.md).

### Instance key {#instance-key}
An API key issued to an agent with the **AgentHive access** capability. It can manage only that agent's direct children and does not expire while the capability remains enabled. See [instance-scoped API keys](security.md#instance-api-keys).

### Parent and child agents {#parent-and-child-agents}
A parent agent creates child agents through **AgentHive access**. Children inherit its owner, are linked to it in the Agents table and Hive view, and are removed with it. See [Agents that create agents](../concepts/security-model.md#agents-that-create-agents).

### Owner {#owner}
The owner is the user account that owns an agent or library item. Ownership determines who can manage the item, subject to sharing and administrator access. See [Users and access](../admin/users-and-access.md#owners-and-visibility).

### Persistent agent {#persistent-agent}
A persistent agent keeps its workspace and state so you can return to it after stopping or restarting it. Use it for ongoing work across sessions. See [Agents](../concepts/agents.md).

### Persistent volume claim (PVC) {#persistent-volume-claim-pvc}
A persistent volume claim (PVC) asks Kubernetes for storage that outlives an individual pod. AgentHive uses persistent volumes for agent workspaces and other data. See [Storage](storage.md#persistent-volumes-and-deletion).

### Phase {#phase}
The phase is the badge that says where an agent is, such as **Provisioning**, **Running**, **Degraded** or **Failed** (and **Succeeded** for a finished task). See [Agents and the Hive view](../use/agents.md#phase-badge).

### Pod {#pod}
A pod is the Kubernetes unit that runs one or more containers. AgentHive's agent runtime and tools run in pods. See [The harness](../concepts/harness.md).

### Pod Security level {#pod-security-level}
A Pod Security level is a Kubernetes baseline for restricting what workloads may do. AgentHive applies a level to agent namespaces based on its security settings. See [Security reference](security.md#namespaces-and-pod-security-admission).

### Restart pending {#restart-pending}
**Restart pending** means a change has been saved that needs an agent restart before it takes effect. Restart the agent when it is convenient. See [Agents and the Hive view](../use/agents.md#restart-pending).

### RuntimeClass {#runtimeclass}
A RuntimeClass selects a container runtime configuration for a pod, which can provide additional isolation. Some AgentHive capability settings can select a RuntimeClass when the cluster offers one. See [The Harness page](../admin/harness-page.md#buildkit-isolation).

### Saved config {#saved-config}
A saved config is a snapshot of an agent's configuration that can be used to start another agent of the same type. Depending on the agent, it can include tool settings and session data. See [Agents](../concepts/agents.md).

### Kubernetes Secret {#kubernetes-secret}
A Kubernetes Secret stores sensitive data for use by workloads or cluster services. AgentHive uses these for credentials and other protected values; access to them should be restricted. See [Security reference](security.md#data-deletion-and-retention).

### Skills outdated {#skills-outdated}
**Skills outdated** is a purple badge on an agent that uses a custom skill someone has since edited. Click it to see what changed and apply the new version; no restart is needed for Claude Code and opencode. Codex requires a restart to pick up skill content changes. See [Agents and the Hive view](../use/agents.md#skills-outdated).

### SSH deploy key {#ssh-deploy-key}
An SSH deploy key is a private key used to authenticate when cloning or pushing a repository. Attach one to an agent that needs access to a private repository. See [Credentials, repositories and saved configs](../use/credentials.md#credentials).

### Kubernetes StatefulSet {#kubernetes-statefulset}
A Kubernetes StatefulSet manages a workload that keeps stable storage and identity across restarts. AgentHive uses one for a persistent agent. See [Agent lifecycle](../concepts/agent-lifecycle.md).

### StorageClass {#storageclass}
A StorageClass tells Kubernetes how to provision persistent storage. The cluster's default StorageClass is used when an agent needs a persistent volume and no other class is selected. See [Storage](storage.md#persistent-volumes-and-deletion).

### Subject {#subject}
A subject is the identity string AgentHive records as an owner, such as `local:alice` for a local account or `proxy:<id>` for a user signed in through an authenticating proxy. See [Users and access](../admin/users-and-access.md#owners-and-visibility).

### Task agent {#task-agent}
A task agent runs one task and then stops, rather than keeping a long-lived workspace for ongoing work. See [Agents](../concepts/agents.md).

### Task on a persistent agent {#task-on-a-persistent-agent}
A task on a persistent agent is queued work that runs in an existing persistent agent's environment. It lets you ask for a focused task while keeping that agent's workspace. See [Tasks](../use/tasks.md#tasks-on-persistent-agents).

### Toolbox {#toolbox}
The toolbox is the image containing common command-line tools used by an agent, such as Git and shells. It works alongside the agent runtime and can be configured by an admin. See [Create and edit an agent](../use/create-edit-agent.md#agent-tools-toolbox).

### Update available {#update-available}
**Update available** means an agent's configured workload can be refreshed to pick up changes that are available to it. Review the update and apply it from the agent controls. See [Agents and the Hive view](../use/agents.md#update-available).
