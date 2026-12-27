# Terminal

The Terminal capability gives opencode agents an optional terminal that
runs the opencode TUI, accessible from the agent's page and, optionally,
from a public hostname.

For Claude Code, Codex and pi, the terminal is built in as their main UI
in persistent mode. These agents show a "built in" chip on the Terminal
row and can't remove it. The **Configure** option on that row sets the
terminal's external URL.

## How to enable and configure

**opencode**: the Terminal capability is pre-added for persistent agents.
You can remove it if you only want the web UI. Task agents have no terminal.

Task agents of every type run without a terminal, though their page may show a
**TTY** tab while the task runs.

**Claude Code, Codex, pi**: the terminal is built in and can't be removed.
Open **Configure** on the Terminal row to set an external URL and choose
whether it uses Password or AgentHive sign-in.

**External URL**: in **Configure**, tick **Terminal** and either type a
**Host** or leave **Host** empty for the default `hive-<id>-tty.<domain>`
(it needs a domain in **Settings → Domain**; without one, type a host).
Leave **Terminal** unticked for no external URL. The dashboard's embedded
terminal works without one.

## Prerequisites

- **Agent type**: opencode (optional); Claude Code, Codex, pi (built in)
- **Mode**: persistent only
- **Toolbox**: no

## External URL protection

With Password protection, the terminal uses the agent's server password.
Copy it from the Agents table's **Copy TTY password** button. With AgentHive
sign-in, access follows your AgentHive session and access to the agent. The
embedded terminal on the agent's page doesn't require a password.

## See also

- [Work with an agent](../agent-page.md#tty): using the terminal, and the
  separate **Bash** tab that every agent has
- [External URLs](../external-urls.md): setting up the terminal's hostname
