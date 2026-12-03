# External URLs

You don't need an external URL to use an agent: its terminal, shell and
browser all work inside AgentHive, on the
[agent's page](agent-page.md). An external URL gives one part of an agent
its own web address, for example `https://hive-k7x2m9pq4rtz-tty.example.com`,
so you can open it in a browser tab of its own or reach it from somewhere
the AgentHive UI isn't.

New agents get **no** external URLs unless you ask for one.

## What can have one

Each part of an agent that has a web interface (AgentHive calls these
*surfaces*) can get its own address:

| Surface | Default address | When it's available |
|---|---|---|
| opencode's web UI | `hive-<id>-ui.<domain>` | opencode, persistent agents |
| The terminal (Claude Code's and Codex's main UI, opencode's extra terminal) | `hive-<id>-tty.<domain>` | Claude Code and Codex: persistent agents; opencode: with the Terminal capability |
| The browser's desktop | `hive-<id>-browser.<domain>` | Browser capability |
| The code-server IDE | `hive-<id>-code.<domain>` | code-server capability |

A few things only work through an external URL: opencode's web UI and the
code-server IDE have no tab inside AgentHive. The terminal and the browser
work both ways.

Task agents never get external URLs.

## Give a surface an address

In the create or edit dialog:

- **opencode's web UI**: under **Advanced → Exposure** on the Agent step.
- **Everything else**: on the Capabilities step, open the capability's
  **Configure** and tick its surface (for example **Web UI** on the
  Browser). For Claude Code and Codex, the terminal is the Terminal row's
  **Configure**.

Then choose one of:

1. **Type a hostname** of your own. It's used as-is.
2. **Tick Generate default hostname** to get `hive-<id>-<suffix>.<domain>`.
   The domain is the one an admin set in **Settings → Domain**; without
   one, this option isn't there. The `<id>` is assigned when the agent is
   created.
3. **Leave it empty** for no address.

To change an address later, **Edit** the agent and type a new one; to
remove it, clear the field and save. (The Generate checkbox only appears
when creating.)

## Sign in to an external URL

Each address asks for a password; the Agents table's **Copy … password**
buttons fetch it, and show the username to use. See
[Row actions](agents.md#row-actions).

These passwords are a convenience, not real protection for something on
the internet. If an address can be reached from outside your network, put
an authenticating proxy (such as oauth2-proxy) in front of it. Inside the
cluster, whether other users' agents can reach an agent depends on
[network isolation](../admin/network.md).

## Settings for admins

**Settings → Domain** sets the domain for generated addresses
(`hive-<id>-<suffix>.<domain>`). Leave it empty and users can only type
addresses by hand.

**Give new agents a public hostname by default**, in the same place,
decides what an untouched field gets when someone creates an agent:

- **Off** (the default): no address unless the user asks for one.
- **On**: a generated address for every surface the agent has, as before
  v0.6.

Changing either setting doesn't change existing agents: each agent keeps
the addresses it has. With the switch on, though, an edit that turns on a
new capability on an existing agent can give that capability's surface a
generated address.

Whether addresses use Ingress or Gateway API HTTPRoutes is set in
**Settings → Routing**.

## When two agents want the same address

If an address you type is already used by another Ingress or HTTPRoute on
the cluster (including another agent's), or by another surface of the same
agent, the dialog shows an amber warning. You can still go ahead ("Save
anyway", "Create anyway"), but traffic for that address may reach the wrong
agent.

Once the agent is running, a conflict shows it as **Degraded**, with the
details on its [Status tab](agent-page.md#status). AgentHive checks again
every 2 minutes (sooner while a conflict is active). If the agent is
Degraded for another reason, such as a crashing container, that reason is
shown instead.

The API equivalents (the tri-state host fields and `defaultHosts`) are in
the [API reference](../api/index.md).
