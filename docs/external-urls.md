# External URLs

An external URL makes an agent surface reachable from outside the cluster.
By default, new agents get **no** public hostname. You must explicitly
request one, or change the fleet-wide default-exposure setting.

## What an external URL enables

When a surface has a public hostname, AgentHive creates a Service and an
Ingress (or HTTPRoute) that routes traffic to the agent pod. The URL is
reachable from any network that can reach the cluster's ingress controller.

A hostname on a surface does **not** mean the agent's embedded UI is
available there. For example, an opencode terminal URL (`-tty` suffix) is
a separate TTY endpoint, not the opencode web UI. The embedded tabs
(TTY, Browser, IDE) on the agent page are only available when the
corresponding capability is enabled and the instance workload is running.
A hostname alone does not make an embedded surface available.

## Embedded vs. external capability surfaces

Some capabilities provide an embedded tab on the agent page, an external
URL, or both — availability depends on the specific capability and its
configuration:

- **Embedded** — the tab on the agent page (e.g. Browser, TTY). Only
  available when that capability is enabled and the instance is in a
  running state. No external URL needed.
- **External** — a public hostname routed through the cluster ingress.
  Requires the capability to be enabled **and** the surface's external
  toggle switched on. Only then do the Host and Password fields appear.

For example, the Browser capability can be used inside the agent page
without any external URL. Enabling the external surface gives a separate
URL for direct browser access. Some capabilities (such as code-server)
only provide an external URL and have no embedded tab.

## Choosing a hostname

When creating or editing an instance, each surface with an external toggle
offers three options:

1. **Custom hostname** — type any valid hostname in the Host field. Used as-is.
2. **Generate default hostname** — tick the checkbox. The server generates
   `hive-<id>-<suffix>.<domain>` where the ID is assigned at creation
   time and the domain comes from Settings → Domain.
3. **No hostname** — leave the field empty without ticking Generate. The
   surface is accessible only through the embedded tab (if available).

The available surfaces and their suffixes:

| Surface | Suffix | Requirement |
|---|---|---|
| Main agent UI (opencode WEB UI, Claude terminal, Codex terminal) | `-ui` for opencode, `-tty` for Claude/Codex | Persistent mode |
| opencode extra terminal | `-tty` | Terminal capability enabled |
| Browser Web UI | `-browser` | Browser capability enabled |
| code-server IDE | `-code` | code-server capability enabled |

In edit mode, the Generate checkbox is not shown. To remove an external
URL, clear the Host field and save. To change it, type a new hostname.

## Configuring the default domain

**Settings → Domain** sets the fleet-wide domain used for generated
hostnames. The pattern is `hive-<id>-<suffix>.<domain>`.

Leaving the domain blank means no default hostname can be generated;
hostnames can only be typed by hand.

### Default-exposure switch

The **Give new agents a public hostname by default** checkbox in Settings
→ Domain controls whether an untouched hostname field on create gets a
generated hostname:

- **Off** (default): new agents get no public hostname unless the create
  dialog explicitly asks for one. This is the secure default.
- **On** (legacy): new agents automatically get a generated hostname for
  every enabled surface, matching the pre-v0.6 behavior.

Changing the setting alone does not rewrite current hosts. When the
setting is **On**, a later update that newly enables an applicable
capability on an existing instance may generate a default hostname for
that surface — a default domain must be configured for the hostname to
be generated. Only enabled and applicable surfaces are eligible; not
every surface gets one.

## Existing instances

Updating the fleet domain or the default-exposure switch does not change
existing instances. Hostnames are persisted per instance. To add or remove
an external URL on an existing agent, use **Edit** and modify the Host
field for the relevant surface.

## No-domain and task-mode limitations

- **No domain configured**: the Generate default hostname option is not
  available. You can still type a custom hostname manually.
- **Task mode**: task instances never get generated hostnames. The REST
  API rejects non-empty hostname fields for task mode with a validation
  error. The chart does not render a Service, Ingress, or HTTPRoute for
  task-mode instances — the browser and terminal run as native Kubernetes
  sidecars inside the Job pod.

## Passwords and authentication

Surface authentication varies: some surfaces use HTTP basic auth, others
use a password-based login form (for example, code-server). Multiple
surfaces can share the same password. These per-surface credentials are
not sufficient for internet exposure. For exact configuration, credential
details, and risk assessment, see [security.md](security.md).

Basic auth is a convenience, not a replacement for an authenticating proxy.
For production deployments, place a real proxy (e.g. oauth2-proxy) in front
of the ingress. A reachable ingress is only as restricted as your
network policy allows; see `security.md` for `networkPolicy.exposedPorts`.

## Hostname conflicts

When an explicitly-set hostname collides with an existing Ingress or
HTTPRoute on the cluster, or with another surface in the same instance,
the create or edit dialog shows an amber warning. The operation is not
blocked — you can proceed with "Save anyway" or "Create anyway" — but
traffic may route to the wrong instance.

After deployment, if the instance's workload is Running and a hostname
conflict exists, the instance shows **Degraded** with the conflict
details on the Status tab. The conflict is re-evaluated periodically
(every 2 minutes for running instances, faster when a conflict is active).
If the workload is already Degraded for another reason (e.g. a container
crash), that reason takes precedence. Only conflicts on exposed hostname
fields (non-empty hosts where the capability is enabled) are checked.

## API reference

For the tri-state host semantics, `defaultHosts` field, and update pointer
semantics, see the [REST API reference](api.md#hostnames).
