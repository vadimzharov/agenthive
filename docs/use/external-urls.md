# External URLs

You don't need an external URL to use an agent: its terminal, shell and
browser all work inside AgentHive, on the
[agent's page](agent-page.md). An external URL gives one part of an agent
its own web address, for example `https://hive-k7x2m9pq4rtz-tty.example.com`,
so you can open it in a browser tab of its own or reach it from somewhere
the AgentHive UI isn't.

New agents get **no** external URLs unless you ask for one.

This page is about the agent itself. To give an address to an app the agent built,
see [Put an app on a URL](publish-an-app.md).

## What can have one

Each part of an agent that has a web interface can get its own address:

| Part of the agent | Default address | When it's available |
|---|---|---|
| opencode's web UI | `hive-<id>-ui.<domain>` | opencode, persistent agents |
| The terminal (Claude Code, Codex and pi's main UI, opencode's extra terminal) | `hive-<id>-tty.<domain>` | Terminal agents: persistent agents; opencode: with the Terminal capability |
| The browser's desktop | `hive-<id>-browser.<domain>` | Browser capability |
| The code-server IDE | `hive-<id>-code.<domain>` | code-server capability |
| The web share: pages and files the agent shares | `hive-<id>-share.<domain>` | Web share capability |

Some parts need an external URL: opencode's web UI and the code-server IDE.
The IDE also has an **IDE** tab on the agent's page. It embeds the IDE when
AgentHive sign-in is enabled and the IDE address can be framed from the
AgentHive main address; otherwise the tab explains what to change and offers
**Open in new tab** when the IDE has a URL. The terminal, browser and web
share work both inside AgentHive and through their own external URLs (the web
share's tab is on the agent's page; see [Web share tab](#share-tab)).

Task agents never get external URLs.

## Set up an external URL

In the create or edit dialog:

- **opencode's web UI**: under **Advanced → Exposure** on the Agent step.
- **Everything else**: on the Capabilities step, open the capability's
  **Configure** and tick its option (for example **Web UI** on the
  Browser). For terminal agents, the terminal is the Terminal row's
  **Configure**.

Then choose one of:

1. **Type a hostname** of your own. It's used as-is.
2. **Tick Generate default hostname** to get `hive-<id>-<suffix>.<domain>`.
   The domain is the one an admin set in **Settings → Hostnames and routing → Domain**; without
   one, this option isn't there. The `<id>` is assigned when the agent is
   created.
3. **Leave it empty** for no address.

When you add code-server, its IDE URL is preselected if Settings has a
default domain. You can clear the checkbox before saving. The web share stays
off by default because it serves pages and files the agent writes. This
per-capability default is separate from the agent hostname
`exposeByDefault` setting. Without a configured domain, code-server also
starts unchecked. Existing agents and saved templates keep their current
values; this default applies when adding the capability.

For code-server, the web share, the browser's **Web UI** and opencode's
separate terminal, the option is a checkbox with a **Host** field: tick it and leave **Host** empty to get the default address
`hive-<id>-<suffix>.<domain>`, or type your own. Without a domain in
**Settings → Hostnames and routing → Domain**, leaving **Host** empty returns an error; type a
host instead.
Agents created before this behavior keep their existing address settings
until you edit that external URL. When you change an external URL, leaving
**Host** empty fills in the default address.

To change an address later, **Edit** the agent and type a new one; to
remove it, clear the field and save. (The Generate checkbox only appears
when creating.)

## Sign in to an external URL

The terminal, browser, opencode's web UI, code-server IDE, web share, and
capability addresses whose definitions support it can use either **Password**
or **AgentHive sign-in**. The create and edit dialogs show
**Protected by** beside each host. AgentHive sign-in requires an AgentHive
session and access to that agent. The Connections menu says **Sign in with
AgentHive** and does not offer a password for those addresses. Scripts
cannot use this sign-in flow; scripts and `opencode attach` from outside the
cluster need Password for opencode's web UI. A capability definition must
declare sign-in support before the option appears.

The code-server IDE also supports AgentHive sign-in when its image is
`agenthive-code-server:v0.1.3` or later. Custom code-server images stay on
Password. After you switch between Password and AgentHive sign-in, restart the
agent. Until it restarts, the IDE URL shows an error page after switching to
AgentHive sign-in.

For an external URL set to **Password**, the web share asks for username
`share` and the password from the Agents table's **Copy Web share password**
button. An external web share set to **AgentHive sign-in** instead uses your
AgentHive session and does not ask for that password. The web share tab on
the agent's page also uses your AgentHive access without a password.

Other addresses that don't support AgentHive sign-in use a password. The
Agents table's **Copy … password** buttons fetch it, and show the username to
use. See
[Row actions](agents.md#row-actions).

AgentHive checks access on every request. Signing out on AgentHive ends
access to an agent address within an hour. An already open terminal
connection can last up to 12 hours. Restarting AgentHive closes open
connections; the terminal reconnects while its sign-in is still valid.

These passwords are a convenience, not real protection for something on
the internet. If an address can be reached from outside your network, put
an authenticating proxy (such as oauth2-proxy) in front of it. Inside the
cluster, whether other users' agents can reach an agent depends on
[network isolation](../admin/network.md).

## Settings for admins

**Settings → Hostnames and routing → Domain** sets the domain for generated addresses
(`hive-<id>-<suffix>.<domain>`). Leave it empty and users can only type
addresses by hand.

**Give new agents a public hostname by default**, in the same place,
decides what an untouched field gets when someone creates an agent:

- **Off** (the default): no address unless the user asks for one.
- **On**: a generated address for every part of the agent that can have
  one, as before v0.6.

**Protection for new URLs** chooses AgentHive sign-in or Password for new
terminal, browser, and supported capability addresses. Existing addresses
keep their saved mode. When sign-in is unavailable, the dialog uses Password
and explains why.

Changing either setting doesn't change existing agents: each agent keeps
the addresses it has. With the switch on, though, an edit that turns on a
new capability on an existing agent can give that capability a generated
address.

Whether addresses use Ingress or Gateway API HTTPRoutes is set in
**Settings → Hostnames and routing → Agent routes**.

## Share pages and files {#share-pages-and-files}

With the **Web share** capability, the agent gets a small web server that
serves one folder, `/workspace/public`, read-only. The agent is told to put
what it wants to show you there, such as an HTML report, a built site, a
chart or a zip file, and to reply with its link, for example
`https://hive-<id>-share.<domain>/report.html`.

- A page opens in the browser. A folder's address shows a list of its
  files to download, even when the folder has an `index.html`, so open a
  site through its page's own link.
- With **Password** protection, the address asks for username `share` and
  the password from the Agents table's **Copy Web share password** button.
  With **AgentHive sign-in**, it uses your AgentHive session instead.
- Only `/workspace/public` is served. The rest of the workspace, the
  agent's config and its credentials are not reachable through it.
- The server only hands out files; it doesn't run anything the agent puts
  there.
- Anyone with the address and the password can read the whole folder. Ask
  the agent not to put secrets there.

Add the capability on the Capabilities step, open its **Configure** and
tick **Share web server** for the external URL. It's for persistent agents
only. If the agent gets the URL after it has started, restart it so it
learns the address. Until the URL is on, the agent tells you where it saved
the file.

### Web share tab {#share-tab}

Even without an external URL, the web share is available as a **Web share** tab
on the [agent's page](agent-page.md). The tab shows the share's content in a
sandboxed iframe proxied through AgentHive, so no password is needed — access
follows AgentHive's own authorization. Pages that use absolute links
(`/style.css`, for example) won't load in the tab; use the external URL for
those. Browser storage (cookies, `localStorage`) is also unavailable in the
tab.

If the agent is running but its proxy Service doesn't exist yet (for example,
after an upgrade that adds proxy support), the tab shows a message asking you
to run **Update** first.

An info icon appears on the tab when no external URL is configured, with a
tooltip explaining that absolute links and browser storage need the external
URL.

## When two agents want the same address

If an address you type is already used by another Ingress or HTTPRoute on
the cluster (including another agent's), or by another part of the same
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
