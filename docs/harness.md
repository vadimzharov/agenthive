# The configurable harness

AgentHive runs every coding agent inside a **harness assembled per instance** —
a minimal, unprivileged base with only the abilities you explicitly give it.
Each capability is an opt-in, scoped, visible addition. The harness can be
tailored per user or per team.

## Why a harness?

A coding agent can do whatever its environment can do. The real security
boundary is the environment — tools, network access, credentials, cluster
permissions — not the model. AgentHive treats that environment as a harness
assembled per instance, rather than one fat image with everything in it.

The core principle: **an agent starts from a minimal, unprivileged base and
only gets the abilities you explicitly give it.**

## The minimal base

Every agent pod has two layers:

**Agent runtime (always mounted).** The `agents/agent-runtime` image provides
what the pod needs to boot and serve its terminal: `tini` (PID 1), `su-exec`
(for the root-to-agent-user drop in Claude/Codex entrypoints), `tmux`,
`ttyd`, terminfo, `ps`, CA certificates, and the Claude and Codex CLIs.
Mounted into every pod at `/opt/agent-runtime`, regardless of toolbox state.

**Toolbox (optional, enabled by default).** The `agents/agent-tools` image
adds `git`, `ssh`, `kubectl`, `helm`, `buildctl`, `crane`, compilers, and
other development tools. Mounted at `/opt/agent-tools` only when the toolbox
is enabled. When turned off, the agent can chat and edit files but cannot
clone repositories, use SSH, or run capabilities that depend on toolbox
binaries. AgentHive rejects the incompatible combination at create and update
time (`validateToolbox` in `internal/instances/toolbox.go`).

**Agent images.** opencode uses the upstream `ghcr.io/anomalyco/opencode`
image. Claude and Codex use the vendor `node:22-alpine` image, unmodified.
Neither image is custom-built by AgentHive; missing tools are supplied by
the runtime and toolbox layers. The vendor images may also contain their own
binaries (e.g. `node`, `npm`, `curl` in `node:22-alpine`) that remain
available even when the toolbox is off.

**Entrypoint behavior.** opencode entrypoints run directly as UID 1000
(non-root). Claude and Codex entrypoints start as root only to set up the
user and the PVC, then drop to an unprivileged user via `su-exec`. The
dashboard's Bash (root) tab is a documented exception — it runs as root
directly and has full container access. See [Security notes](security.md).

**Persistent vs. ephemeral storage.** Each instance has PVCs for workspace,
config, and data that survive pod restarts. Everything else (the agent
process state, `/tmp`, emptyDir volumes) is ephemeral.

## Default isolation (what every instance gets)

| Guarantee | How |
|---|---|
| **Own namespace** | `hive-<id>` with Pod Security Admission enforced at `restricted` (`internal/instances/namespace.go:24`) |
| **ResourceQuota + LimitRange** | Fleet-wide defaults applied per namespace (`namespace.go:103-160`) |
| **Default-deny ingress** | `NetworkPolicy` denies all inbound traffic by default (`networkpolicy_multiuser.go:67-118`) |
| **No Kubernetes API access** | `automountServiceAccountToken: false` at the pod level; SA token is mounted on the agent container only when an extension that needs cluster API access is enabled (e.g. k8s-sandbox) (`charts/agenthive-instance/templates/statefulset.yaml:83`) |
| **Per-instance passwords** | opencode, ttyd, code-server, and browser each have their own generated password |

### Known gaps

- **Egress is open by default.** The `NetworkPolicy` AgentHive applies only
  covers ingress. Consider adding a cluster-level egress policy to restrict
  access to sensitive destinations (cloud metadata service, Kubernetes API
  server). See [Security notes](security.md).
- **No built-in auth in `none` mode.** `auth.mode=none` means no login and
  everyone is admin. Use `local` or `proxy` for anything beyond a single
  trusted workstation.
- **AgentHive's own ServiceAccount has broad permissions.** It needs
  cluster-scoped access to Namespaces, Secrets, workloads, and more.
  See [AgentHive RBAC and compromise impact](security.md#agenthive-rbac-and-compromise-impact).
- **NetworkPolicy effectiveness depends on CNI.** Standard `NetworkPolicy`
  objects require a CNI that enforces them (Calico, Cilium, kube-router).
  On a non-enforcing CNI (plain Flannel), the policies are silently a no-op.

## Capabilities (opt-in additions)

Each capability is independently toggleable. The table below describes every
capability that can be enabled on an instance, what it adds, and its scope.

| Capability | What it adds | Requires toolbox | Namespace | Blast radius |
|---|---|---|---|---|
| **buildkitd** | In-namespace image builds via BuildKit | Yes (`buildctl`) | `hive-<id>-build` (PSA `privileged`) | Build socket reachable from agent pods with `agenthive.io/buildkit-client: "true"` label only. Sandbox workloads cannot reach buildkitd. |
| **registry** | In-cluster unauthenticated container registry | Yes (`crane`) | `hive-<id>-registry` (PSA `restricted`) | TCP 5000 reachable only from this agent's pod and its buildkitd. No auth, no TLS. Other agents and namespaces cannot reach it. |
| **k8s-sandbox** | Admin access to one separate namespace | Yes (`kubectl`, `helm`) | `hive-<id>-sandbox` (PSA `restricted`) | Agent can deploy workloads, ConfigMaps, Secrets, and ClusterIP Services in the sandbox namespace only. Uses the scoped `agenthive-sandbox` ClusterRole which excludes `bind` and `escalate` on ClusterRoles. |
| **k8s-awareness** | Informational skill: agent knows it runs in K8s | No | N/A | Information only — no API access, no sidecars. Skill instructions can influence actions taken with existing permissions. |
| **browser** | Chromium sidecar with noVNC web UI | Yes (CDP helper runs on toolbox `node`) | Same pod | Web UI exposed on port 5800. CDP port (9222) stays inside the pod. Runs as UID 1000, read-only root filesystem, all capabilities dropped. Chromium's own sandbox is disabled (`--no-sandbox`) under restricted PSA. |
| **browser-headless** | Headless Chromium, CDP only | Yes (CDP helper runs on toolbox `node`) | Same pod | CDP port (9222) stays inside the pod. No web UI. Mutually exclusive with `browser`. |
| **code-server** | VS Code web IDE sharing workspace PVC | No | Same pod (sidecar) | Browser IDE on port 8080, password-protected. Runs non-root, all capabilities dropped. |
| **opencodeTerminal** | ttyd terminal for opencode | No | Same pod | Terminal on port 4096. opencode only (rejected for Claude/Codex). |
| **Skills** | Agent instructions (SKILL.md files) | Depends on capability | N/A | Instructions only, no extra privileges. Skill instructions can influence actions taken with existing permissions. |
| **Credentials** | SSH keys, env secrets, docker config | Depends on use | N/A | Attached per instance, write-only from the admin's view (never shown back), and blocked from deletion while attached. Credential values are copied into the instance's namespace Secret at apply time. |
| **Repositories** | Git repos cloned at install | Yes (`git`, `ssh`) | N/A | Cloned into the workspace PVC. Uses the attached SSH credential if configured. |

### Capability namespaces

Extensions that declare a `namespace` block in their `AgentCapability`
definition (registry, k8s-sandbox, …) run in a dedicated namespace
(`hive-<id>-<shortName>`). Each gets Pod Security Admission, a
ResourceQuota and LimitRange, a default-deny ingress NetworkPolicy, and
per-peer allow policies from the definition's `access` entries.

## Example harnesses

The same platform can produce very different blast radii:

**Chat-only agent.** Minimal runtime, no toolbox, no repositories, no
credentials. The agent can chat and edit files in `/workspace`. Claude and
Codex containers still have `node` and `npm` from the vendor
`node:22-alpine` image. No git, ssh, curl, compilers, or kubectl. This is a
capability limit, not an isolation boundary — the agent still runs code and
egress is open.

**App developer.** Repository with an SSH deploy key, buildkitd, and registry
enabled. The agent can clone code, build images, and push to an isolated
in-cluster registry. No Kubernetes cluster access. If toolbox is enabled
(with repositories), toolbox-dependent capabilities can also be turned on.

**Platform engineer.** Everything above plus k8s-sandbox and browser. The
agent can deploy and test workloads in its sandbox namespace and drive a
real browser for end-to-end testing. The sandbox is a separate namespace
with its own PSA and resource limits; the agent cannot reach the buildkitd
or affect other instances.

## Visibility and control

- **Hive view** shows each instance's capabilities at a glance (capability
  hexes on the agents list page).
- **Edit instance** changes the harness. Agent StatefulSets use the
  `OnDelete` update strategy: a healthy pod keeps running on the old
  revision until it's deleted, showing "Restart pending" so the admin can
  choose when to restart. A stuck pod is replaced automatically.
- **Delete** removes the namespace and everything in it (unless
  `volumeRetentionPolicy: retain` is set).

## Threat model summary

| Threat | What AgentHive does | What is still on you |
|---|---|---|
| Agent escapes its namespace | Namespace isolation, PSA `restricted`, default-deny ingress, no K8s API access by default | Egress is open by default; add an egress NetworkPolicy |
| Agent reads another agent's secrets | Per-instance namespace, scoped NetworkPolicies, no cross-namespace access | AgentHive's own SA can read all Secrets cluster-wide |
| Compromised AgentHive backend | Non-root Deployment, read-only root filesystem | AgentHive SA has broad permissions; compromising it is effectively equivalent to compromising the cluster |
| Prompt injection → exfiltration over network | Credentials attached per-need, not globally | Egress is open; add egress policy to block cloud metadata IPs and sensitive destinations |
| Compromised browser sidecar | UID 1000, read-only root FS, all capabilities dropped, no K8s token | Same network namespace as the agent pod; can reach whatever the agent can reach |
| Skill instructions influence agent actions | Skills are instructions only, no extra privileges | Skill instructions can influence actions taken with existing permissions; review custom skills |
| Credential leak via shared credential | Write-only from admin view, blocked from deletion while attached | Attaching a shared credential copies its value into the instance's Secret; any user who attaches it can read the value from their agent's terminal |
| Retained volume data exposure | `volumeRetentionPolicy: retain` keeps PVs after namespace deletion | Retained PVs are cluster-scoped; anyone who can create a PVC that binds them can read the data |

## See also

- [Security notes](security.md): full security model, RBAC, auth modes, and
  privilege table.
- [Architecture](architecture.md): internal design, capabilities system,
  and runtime details.
- [UI guide](ui-guide.md): using the admin UI, including the Harness page.
- [API reference](api.md): REST API endpoints for instances and settings.
