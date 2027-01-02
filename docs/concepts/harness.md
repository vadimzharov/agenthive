# The configurable harness

AgentHive runs every coding agent inside a **harness assembled per instance** —
a minimal, unprivileged base with capabilities added on demand. The toolbox is
enabled by default; each additional capability is opt-in, scoped, and visible.
The harness can be tailored per user or per team.

## Why a harness?

A coding agent can do whatever its environment can do. The real security
boundary is the environment — tools, network access, credentials, cluster
permissions — not the model. AgentHive treats that environment as a harness
assembled per instance, rather than one fat image with everything in it.

The core principle: **an agent starts from a minimal, unprivileged base and
only gets the abilities you enable.** AgentHive rejects capability
combinations that don't make sense (e.g. a toolbox-dependent capability with
the toolbox turned off), but does not control what a vendor's base image
contains — it can only exclude or reject features at the platform level.

## The minimal base

Every agent pod has two layers:

**Agent runtime (always mounted).** The `agents/agent-runtime` image provides
what the pod needs to boot and serve its terminal: `tini` (PID 1), `tmux`,
`ttyd`, terminfo, `ps`, CA certificates, and CLI binaries for the built-in
Claude Code and Codex definitions. Pi's CLI is installed from its pinned npm
package. Custom definitions provide their own CLI through their image or npm
install settings.
Mounted into every pod at `/opt/agent-runtime`, regardless of toolbox state.

**Toolbox (optional, enabled by default).** The `agents/agent-tools` image
adds `git`, `ssh`, `kubectl`, `helm`, `buildctl`, `crane`, compilers, and
other development tools. Mounted at `/opt/agent-tools` only when the toolbox
is enabled. When turned off, the agent can chat and edit files, but AgentHive
rejects managed repository clones and attached SSH credentials, as well as
capabilities that depend on toolbox binaries. This removes the toolbox's SSH
client; a vendor image may still contain its own, so the platform restriction
does not guarantee that SSH binaries or all SSH use are absent. AgentHive
validates these restrictions at create and update time (`validateToolbox` in
`internal/instances/toolbox.go`).

The Harness toolbox catalog can offer **Developer** (the default for new
installs), **Minimal**, and **Kubernetes** images, as well as custom images.
Each entry can declare its commands. Capabilities declare the commands they
need, and AgentHive checks a selected image against those requirements when
the entry has a command list.

New agents follow the selected catalog entry, or the current default. The
agent keeps the rendered repository and tag until **Update** applies a newer
catalog version. Agents can instead pin the exact version. Existing agents
remain pinned when upgrading to a release that introduces catalog following.

Admins can build custom toolbox images on the [Images page](../admin/images.md)
and add them to the [Harness toolbox catalog](../admin/harness-page.md#toolbox).

**Agent images.** opencode uses the upstream `ghcr.io/anomalyco/opencode`
image. Claude Code and Codex use the vendor `node:22-alpine` image; pi uses
`node:24-alpine`. These images are not custom-built by AgentHive; missing
tools are supplied by the runtime and toolbox layers. The vendor images may
also contain their own binaries (such as `node`, `npm` and `curl`) that
remain available even when the toolbox is off.

**How the CLI tools arrive.** Each agent's definition says how its CLI is
installed. opencode's comes in its own image. Claude Code, Codex and pi are
installed from **pinned npm packages**: an `agent-cli-install` init container
on the definition's base image downloads the exact
version, checks the package against the definition's `sha512` integrity,
installs it on the agent's Data volume under `agent-cli/` and runs the CLI's
`--version` before the agent starts. A persistent agent installs a version
once and reuses it after restarts; a task agent installs it on every run.
The install needs the npm registry. Under **Restricted** egress,
npm-installed agents (Claude Code, Codex, pi) need a preset that reaches
the npm registry; image-based agents (opencode) do not. See
[Agent egress presets](../admin/network.md#agent-egress-presets).

Admins can build a digest-pinned agent image from the Images page and apply it
as an override to an npm-based definition. The CLI then comes from that image,
so the agent pod does not need to reach npm during startup. This is useful
under Restricted egress when no npm registry preset is appropriate. The
definition's setup and other behavior still apply. See [Agent images](../admin/images.md#agent-images).

The AgentHive runtime image (tini, ttyd, tmux, su-exec) is separate from the
agent image and attached to every agent pod. By default, an init container
copies its files into a shared volume before the agent starts. If **Image
volume** delivery is selected, Kubernetes mounts the runtime image directly
instead; this requires cluster support for image volumes. The optional
toolbox uses the same delivery choice. The diagram shows both paths:

![AgentHive runtime image delivery to an agent pod](../images/agent-cli-delivery.svg)

Each AgentHive release pins the CLI versions of the built-in definitions
(the Claude Code, Codex and pi npm versions, and the opencode image tag).
Agents show **Update available** when an upgrade brings a newer pin, and use it
after **Update**. Administrators can pin another version on the Harness
page (**Agents**), or point a definition at their own image; see
[Your own images](../admin/install.md#your-own-images). To see the version
in a running agent, open its **Bash** tab and run `claude --version`,
`codex --version` or `opencode --version`.

Resource defaults are stored separately from definitions in **Settings →
Agent resources**. Each CPU or memory request or limit falls through
independently from an agent's saved override to the fleet value and then the
definition value. A changed effective value makes matching rendered agents
show **Update available**.

**Entrypoint behavior.** A single generic entrypoint runs the command
configured by the selected definition directly as UID 1000 (non-root). It
does not have a root phase — no user creation — the container starts as the
agent user.
The dashboard has one **Bash** tab that uses `pods/exec` to start a
`/bin/sh` session as the container's UID 1000, bypassing the entrypoint
script. The shell does not run as root and does not use `su-exec`; the
container is already non-root from `securityContext.runAsUser: 1000`.
The legacy API parameters `?as=root` and `?as=agent` are accepted for
backward compatibility but have no effect.

**Persistent vs. ephemeral storage.** Persistent instances (Kubernetes StatefulSets)
have PVCs for workspace, config, and data that survive pod restarts.
Task-mode instances (Kubernetes Jobs) use a PVC for workspace; config and data are
`emptyDir` volumes unless a saved config is restored into a standalone
config PVC. An `emptyDir` lasts until Kubernetes deletes the task pod, not
merely until the Kubernetes Job reports completion. Everything else (agent process
state, `/tmp`, and other `emptyDir` volumes) is ephemeral in both modes.

## Default isolation (what every instance gets)

| Guarantee | How |
|---|---|
| **Own namespace** | `hive-<id>` with Pod Security Admission enforced at `restricted` (`internal/instances/namespace.go:24`) |
| **ResourceQuota + LimitRange** | Fleet-wide defaults applied per namespace (`namespace.go:103-160`) |
| **Default-deny ingress + allow rules** | `NetworkPolicy` denies all inbound traffic by default, then allows specific ports (4096, 7681, 8080, 8081, 5800) from configured sources. In `open` mode (default) any pod can reach those ports; in `restricted` mode only the agent's own namespace, its sandbox, the AgentHive namespace, and configured peers are allowed (`networkpolicy_multiuser.go:67-224`) |
| **No Kubernetes API access** | `automountServiceAccountToken: false` at the pod level; SA token is mounted on the agent container only when an extension that needs cluster API access is enabled (e.g. k8s-sandbox) (`charts/agenthive-instance/templates/statefulset.yaml:83`) |
| **Service credentials** | opencode HTTP auth and ttyd share the instance's server password; ttyd is present for Claude/Codex and optional for opencode. External terminal, browser, opencode web UI, code-server IDE, web share and supported capability URLs can use Password or AgentHive sign-in. AgentHive generates a value when one is not supplied, but supplied values may be reused, so passwords are not guaranteed to be distinct. |

### Known gaps

- **Egress is open by default.** The `NetworkPolicy` AgentHive applies only
  covers ingress. The **Network** page's **Agent egress** switch can
  restrict outbound traffic with egress presets. See [Agent egress
  presets](../admin/network.md#agent-egress-presets) for the switch and
  preset catalog. The optional [egress
  proxy](../admin/network.md#egress-proxy) takes away the direct way to the
  internet in either setting.
- **No built-in auth in `none` mode.** `auth.mode=none` means no login and
  everyone is admin. Use `local`, `oidc` or `proxy` for anything beyond a single
  trusted workstation.
- **AgentHive's own ServiceAccount has broad permissions.** It needs
  cluster-scoped access to Namespaces, Secrets, workloads, and more.
  See [AgentHive RBAC and compromise impact](../reference/security.md#agenthive-rbac-and-compromise-impact).
- **NetworkPolicy enforcement is CNI-dependent.** Standard `NetworkPolicy`
  objects require a CNI that enforces them (Calico, Cilium, kube-router).
  On a non-enforcing CNI (plain Flannel), the policies are silently a no-op
  and agents can reach each other's registry and buildkitd, which have no
  auth of their own.

## AgentHive CA certificate {#agenthive-ca-certificate}

When internal HTTPS is enabled, each persistent or task agent gets AgentHive's
CA certificate as a read-only file at
`/etc/agenthive/ca/ca.crt`. The `AGENTHIVE_CA_FILE` environment variable
contains that path. The certificate is not added to the system trust store,
so pass it explicitly to tools that support a CA file. For example, from an
agent you can call the in-cluster Kubernetes Service with:

```sh
curl --cacert "$AGENTHIVE_CA_FILE" \
  https://agenthive.<namespace>.svc/api/version
```

AgentHive publishes the certificate to agents of built-in and custom types.
Disabling internal TLS removes the published CA Kubernetes ConfigMaps, certificate mount and environment variable.

## Capabilities (opt-in additions)

Each capability is independently toggleable. AgentHive stores the selected
settings in the `capabilities` map on the AgentInstance resource.

See the [Capabilities](../use/capabilities/index.md) section for what each one does,
its prerequisites, configuration, and security implications. The table below
summarizes their infrastructure impact.

| Capability | What it adds | Requires toolbox | Namespace | Blast radius |
|---|---|---|---|---|
| **buildkitd** | In-namespace image builds via BuildKit | Yes (`buildctl`) | `hive-<id>-build` (PSA `privileged`) | Build socket reachable from agent pods with `agenthive.io/buildkit-client: "true"` label only. Sandbox workloads cannot reach buildkitd. NetworkPolicy enforcement is CNI-dependent. |
| **registry** | In-cluster unauthenticated container registry | Yes (`crane`) | `hive-<id>-registry` (PSA `restricted`) | TCP 5000 reachable only from this agent's pod and its buildkitd, via per-peer NetworkPolicies in the registry namespace. No auth, no TLS. Enforcement is CNI-dependent. |
| **k8s-sandbox** | Admin access to one separate namespace | Yes (`kubectl`, `helm`) | `hive-<id>-sandbox` (PSA `restricted`) | Agent can deploy workloads, Kubernetes ConfigMaps, Kubernetes Secrets, and ClusterIP Services in the sandbox namespace only. Uses the scoped `agenthive-sandbox` ClusterRole which excludes `bind` and `escalate` on ClusterRoles. Namespace isolation is a defense, not an absolute barrier against escape. |
| **k8s-awareness** | Informational skill: agent knows it runs in K8s | No | N/A | Information only — no API access, no sidecars. Skill instructions can influence actions taken with existing permissions. |
| **browser** | Chromium sidecar with noVNC web UI | Yes (CDP helper runs on toolbox `node`) | Same pod | Web UI exposed on port 5800. CDP port (9222) stays inside the pod. Runs as UID 1000, read-only root filesystem, all capabilities dropped. Chromium's own sandbox is disabled (`--no-sandbox`) under restricted PSA. |
| **browser-headless** | Headless Chromium, CDP only | Yes (CDP helper runs on toolbox `node`) | Same pod | CDP port (9222) stays inside the pod. No web UI. Mutually exclusive with `browser`. |
| **code-server** | VS Code web IDE sharing workspace PVC | No | Same pod (sidecar) | Browser IDE on port 8080, protected by Password or AgentHive sign-in. Runs non-root, all capabilities dropped. |
| **web-share** | Read-only static web server for `/workspace/public` | No | Same pod (sidecar) | rclone `serve http` on port 8081; its external URL uses Password or AgentHive sign-in. Password mode uses HTTP Basic auth (user `share`, generated password). Mounts the workspace read-only, read-only root filesystem, UID 1000, all capabilities dropped. Serves files only; nothing outside `/workspace/public`. |
| **opencodeTerminal** | ttyd terminal for opencode | No | Same pod | Terminal on port 7681 (`opencode serve` uses port 4096). opencode only (rejected for Claude/Codex). |
| **Skills** | Agent instructions (SKILL.md files) | Depends on capability | N/A | Instructions only, no extra privileges. Skill instructions can influence actions taken with existing permissions. |
| **Credentials** | SSH keys, env secrets, docker config | Depends on use | N/A | Attached per instance, write-only from the admin's view (never shown back), and blocked from deletion while attached. Credential values are copied into the instance's namespace Kubernetes Secret at apply time. |
| **Repositories** | Git repos cloned at install | Yes (`git`, `ssh`) | N/A | Cloned into the workspace PVC. Uses the attached SSH credential if configured. |

### Capability namespaces

Extensions that declare a `namespace` block in their `AgentCapability`
definition (registry, k8s-sandbox, …) run in a dedicated namespace
(`hive-<id>-<shortName>`). Each gets Pod Security Admission, a
ResourceQuota and LimitRange, a default-deny ingress NetworkPolicy, and
per-peer allow policies from the definition's `access` entries.

### Declared egress

A capability definition can declare the outbound connections its agent
needs through an `agent.egress` field. These are **internal connections**:
always allowed under **Restricted** egress, regardless of the agent's
presets. For example, k8s-sandbox declares access to the kube-apiserver
(TCP 6443) and the sandbox namespace; the Telegram capability declares
`api.telegram.org` (Cilium host-name rule) and Telegram's published IP
ranges (TCP 443). The k8s-awareness capability declares no egress. See
[Declared egress](../reference/agent-definition.md#declared-egress) for
the field reference.

### Skills

Skills are `SKILL.md` files that give the agent instructions. Each agent
type reads them from a different location:

| Agent | Skill directory |
|---|---|
| Claude Code | `~/.claude/skills/<name>/SKILL.md` |
| Codex CLI | `~/.agents/skills/<name>/SKILL.md` |
| opencode | `~/.config/opencode/skills/<name>/SKILL.md` |

Each AgentHive skill comes from a Kubernetes ConfigMap. For Claude Code and
opencode, the skill's folder is mounted as a whole. For Codex, every file
in a skill (`SKILL.md` plus helper files such as the browser skill's
`cdpshot.mjs`) is mounted on its own as a regular file, because Codex
skips skill files that are symbolic links. Skills you add yourself in these
folders stay on the agent's config volume, next to AgentHive's.

Custom definitions must set skill paths and mount format to match their CLI;
see the [AgentDefinition field reference](../reference/agent-definition.md#paths-and-saved-config).

**Skill content changes.** When a skill's content changes (an override on
the Harness page, a custom skill's content, or a capability's skill),
Claude Code and opencode agents get the new content without a restart.
**A Codex agent sees the change only after a restart**: Kubernetes doesn't
update a file mounted on its own. Adding or removing a skill from an agent
needs a restart for every agent type.

**Removed skills.** When a skill is removed, AgentHive cleans up its
leftover empty `SKILL.md` stubs on the next agent start. An empty skill
directory may remain and is harmless.

## Example harnesses

The same platform can produce very different blast radii:

**Chat-only agent.** Minimal runtime, no toolbox, no repositories, no
credentials. The agent can chat and edit files in `/workspace`. Claude and
Codex containers still have `node` and `npm` from the vendor
`node:22-alpine` image, which may also supply other binaries (e.g. `curl`)
that AgentHive cannot remove from a vendor image. No git, ssh, compilers,
or kubectl from AgentHive's toolbox. This is a capability limit, not an
isolation boundary — the agent still runs code. Egress is open by default;
use egress presets to restrict it.

**App developer.** Repository with an SSH deploy key, buildkitd, and registry
enabled. The agent can clone code, build images, and push to an isolated
in-cluster registry. No Kubernetes cluster access. If toolbox is enabled
(with repositories), toolbox-dependent capabilities can also be turned on.

**Platform engineer.** Everything above plus k8s-sandbox and browser. The
agent can deploy and test workloads in its sandbox namespace and drive a
real browser for end-to-end testing. The sandbox is a separate namespace
with its own PSA and resource limits. The agent can reach its own buildkitd
(when enabled), but sandbox workloads cannot. Network isolation between
namespaces relies on `NetworkPolicy` enforcement, which is CNI-dependent.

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
| Agent escapes its namespace | Namespace isolation, PSA `restricted`, default-deny ingress, no K8s API access by default. These are defenses, not absolute barriers against escape. | Egress presets limit where a non-escaped agent can connect, but egress restrictions alone do not prevent a namespace escape. Namespace escape remains possible (e.g. privileged host PID, kernel exploits). |
| Agent reads another agent's secrets | Per-instance namespace, scoped NetworkPolicies, no cross-namespace access. Enforcement is CNI-dependent. | AgentHive's own SA can read all Kubernetes Secrets cluster-wide |
| Compromised AgentHive backend | Non-root Kubernetes Deployment, read-only root filesystem | AgentHive SA has broad permissions; compromising it is effectively equivalent to compromising the cluster |
| Prompt injection → exfiltration over network | Credentials attached per-need, not globally | Use egress presets on the **Network** page to limit where agents can connect |
| Compromised browser sidecar | UID 1000, read-only root FS, all capabilities dropped, no K8s token | Same network namespace as the agent pod; can reach whatever the agent can reach |
| Skill instructions influence agent actions | Skills are instructions only, no extra privileges | Skill instructions can influence actions taken with existing permissions; review custom skills |
| Credential leak via shared credential | Write-only from admin view, blocked from deletion while attached | Attaching a shared credential copies its value into the instance's Kubernetes Secret; any user who attaches it can read the value from their agent's terminal |
| Retained volume data exposure | `volumeRetentionPolicy: retain` keeps PVs after namespace deletion | Retained PVs are cluster-scoped; anyone who can create a PVC that binds them can read the data |

## See also

- [Security model](security-model.md) and [security reference](../reference/security.md): full security model, RBAC, auth modes, and
  privilege table.
- [The Harness page](../admin/harness-page.md): managing capabilities, toolbox images and skills in the UI.
- [API reference](../api/index.md): REST API endpoints for instances and settings.
- [Design](design.md): how the server, controller, per-agent chart, and capabilities fit together.


## IDE configuration sharing

The code-server sidecar normally receives only the shared workspace and its own data volume. For Claude Code, Codex, pi and OpenCode, an owner can opt in to **Use the agent’s configuration**. AgentHive then copies the rendered agent environment and read-only tool mounts, plus the home, config and data mounts, into code-server. The setting defaults off. This exception gives IDE users access to the agent's credentials and capabilities, so access to the IDE password must be restricted.

For OpenCode, an init container from the agent's own image copies its standalone `opencode` binary, with its ELF interpreter and libraries, to a volume shared with code-server, so the IDE runs the same build as the agent's server, whichever C library the code-server image has. A wrapper first on the IDE's `PATH` selects `attach` for v1 or `--server` for v2 and connects to the pod's existing server; it refuses commands that would start a second server on the shared data. The init container always succeeds: without a usable binary it records why, and only the IDE's `opencode` reports it. See [OpenCode in the IDE](../use/capabilities/code-server.md#opencode-in-the-ide).
