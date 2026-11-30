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
(TTY, Browser, IDE) on the agent page always work regardless of external
URLs.

## Embedded vs. external capability surfaces

Each capability that provides a web UI has two access modes:

- **Embedded** — the tab on the agent page (e.g. Browser, IDE). Always
  available to anyone who can open the agent page. No external URL needed.
- **External** — a public hostname routed through the cluster ingress.
  Requires the capability to be enabled **and** the surface's external
  toggle switched on. Only then do the Host and Password fields appear.

For example, the Browser capability can be used inside the agent page
without any external URL. Enabling the external surface gives a separate
URL for direct browser access.

## Choosing a hostname

When creating or editing an instance, each surface with an external toggle
offers three options:

1. **Custom hostname** — type any valid hostname in the Host field. Used as-is.
2. **Generate default hostname** — tick the checkbox. The server generates
   `hive-&lt;id&gt;-&lt;suffix&gt;.&lt;domain&gt;` where the ID is assigned
   at creation time and the domain comes from Settings → Domain.
3. **No hostname** — leave the field empty without ticking Generate. The
   surface is accessible only through the embedded tab.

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
hostnames. The pattern is `hive-&lt;id&gt;-&lt;suffix&gt;.&lt;domain&gt;`.

Leaving the domain blank means no default hostname can be generated;
hostnames can only be typed by hand.

### Default-exposure switch

The **Give new agents a public hostname by default** checkbox in Settings
→ Domain controls whether an untouched hostname field on create gets a
generated hostname:

- **Off** (default): new agents get no public hostname unless the create
  dialog explicitly asks for one. This is the secure default.
- **On** (legacy): new agents automatically get a generated hostname for
  every surface, matching the pre-v0.6 behavior.

Changing this setting only affects instances created after the change.
Existing instances keep their current hostnames.

## Existing instances

Updating the fleet domain or the default-exposure switch does not change
existing instances. Hostnames are persisted per instance. To add or remove
an external URL on an existing agent, use **Edit** and modify the Host
field for the relevant surface.

## No-domain and task-mode limitations

- **No domain configured**: the Generate default hostname option is not
  available. You can still type a custom hostname manually.
- **Task mode**: task instances never get generated hostnames. The create
  dialog does not offer external URL controls for tasks. If a custom
  hostname was typed, it is accepted but the browser and terminal run as
  native Kubernetes sidecars with no public URL.

## Passwords and authentication

When a surface has an external URL, it is protected by basic authentication
(username and password shown beside the URL in the agents table). For
opencode's main UI the username is `opencode`; for terminals and the
browser it is `admin`. The IDE is password-only with no username.

Basic auth is a convenience, not a replacement for an authenticating proxy.
For production deployments, place a real proxy (e.g. oauth2-proxy) in front
of the ingress. See [security.md](security.md) for the threat model.

## Hostname conflicts

If a hostname collides with an existing Ingress or HTTPRoute on the cluster,
the create or edit dialog shows an amber warning. The operation is not
blocked, but traffic may route to the wrong instance. Conflicting instances
show **Degraded** on the Status tab with conflict details.

## API reference

For the tri-state host semantics, `defaultHosts` field, and update pointer
semantics, see the [REST API reference](api.md#hostnames).
