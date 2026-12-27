# code-server IDE

The code-server IDE adds a VS Code-like web interface as a sidecar
container, sharing the agent's workspace. A human can inspect or edit
files while the agent works. Its persistent volume holds the whole IDE
home, including settings, extensions and other files saved by the IDE.

## How to enable and configure

Add **code-server IDE** on the **Capabilities** step. Open **Configure** to
set its external URL:

When a default domain is configured, adding code-server preselects its URL.
You can untick it before saving. Without a domain, it starts unchecked.
Existing agents and saved templates keep their saved exposure setting.

- Tick the checkbox and either type a hostname or tick **Generate default
  hostname** for `hive-<id>-code.<domain>`.
- Leave it empty for no external URL.

Turning code-server on or off updates the agent pod and may restart it. Its data stays on its existing persistent volume. In **Configure**, set **IDE volume size** to a Kubernetes size such as `8Gi` (at least `1Gi`). Left empty, a new agent gets `5Gi` and an existing volume keeps its current size; setting a larger value grows the volume. It cannot be reduced, and growth requires a storage class that allows expansion.

## How to access it

The agent page always has an **IDE** tab when code-server is enabled. It can
show the IDE there when you set an external URL, choose **AgentHive sign-in**
in Configure, and the IDE address can be framed from AgentHive's main address.
Otherwise, the tab explains what's missing and offers **Open in new tab** if
the IDE has an external URL. In the create dialog, a new agent's IDE follows
**Protection for new URLs** when AgentHive sign-in is available and the
selected code-server image supports it; otherwise it uses **Password**.
Custom images stay on Password. A plain API create request that leaves the
protection mode unspecified uses Password; it does not inherit the UI setting.
AgentHive sign-in requires the AgentHive code-server image v0.1.3 or later.
After you switch between Password and AgentHive sign-in, restart the agent. Until it
restarts, the IDE URL shows an error page after switching to AgentHive sign-in.
Choose **Password** or **AgentHive sign-in** in Configure. With Password,
copy the credential from the Agents table's **Copy code-server password**
button.

In Safari with code-server 4.151.0, the top-left menu button doesn't open,
including in a separate tab. This is a [known VS Code for the web issue](https://github.com/coder/code-server/issues/8216).
Press **F1** to open the Command Palette and reach the same commands.

## Prerequisites

- **Agent type**: all types (agent configuration inheritance is available for Claude Code, Codex, pi and OpenCode)
- **Mode**: persistent only
- **Toolbox**: no (the IDE gets the agent's toolbox only with **Use the agent's configuration**)
- **Git and SSH**: the stock IDE image includes `git` and `openssh-client`. Without **Use the agent's configuration**, the IDE has no git identity from the agent: commits from the IDE fail with "Author identity unknown" unless you set `user.name` and `user.email` in the IDE's terminal (`git config --global user.name "…"; git config --global user.email "…"`).

## Security

code-server runs as a non-root user (ID 1000) with all capabilities dropped. It shares the agent's workspace persistent volume, so it can see and modify the same files the agent works on. Its terminal uses the `/bin/bash` shell when available.

In **Configure**, owners may enable **Use the agent’s configuration**. This is off by default and applies to Claude Code, Codex, pi and OpenCode. For OpenCode, see [OpenCode in the IDE](#opencode-in-the-ide). When enabled, the IDE inherits the agent's environment and credentials, config and home volumes, and read-only tool mounts. IDE users can act with those credentials; protect the IDE password and only enable this for trusted users. The IDE password takes precedence over an agent variable named `PASSWORD`.

Inherited mode uses the separate **Inherited resources** fleet setting (3Gi memory limit by default); otherwise the existing resource setting applies. The code-server data volume is mounted at `/home/coder` when inheritance is off, and at `$HOME/.local/share/code-server` when inheritance is on. The **IDE volume size** setting is empty by default: a new volume gets 5 Gi and an existing volume keeps its current size. An existing volume grows only when the setting is set to a larger size, and keeps its current size when it is the same or smaller; an operator-expanded volume is retained. Shrinking through Edit is rejected. Growth requires a storage class that allows expansion, which AgentHive checks before saving. When an existing agent first starts with code-server image v0.1.1 or later, the image moves the settings and extensions it saved under the former mount (`User`, `extensions` and code-server's other user-data entries at the volume root) to `/home/coder/.local/share/code-server`, so the IDE keeps them. Nothing that already exists there is overwritten. This needs the code-server image from AgentHive: on upgrade, a saved fleet image that is an earlier default (`codercom/code-server:4.140.0` or `agenthive-code-server:v0.1.0`) is dropped so the current default applies; another custom image stays as saved. Open VSX egress is permitted for extension installation.

**IDE data is part of the agent backup.** Git logins, tokens, SSH keys and other files saved in the IDE home are included in agent backup files. Protect the backup file and passphrase accordingly; see [Agent backups](../../reference/security.md#agent-backups).

## Fleet settings

### OpenCode in the IDE

With **Use the agent's configuration** on an OpenCode agent, `opencode` in the IDE's terminal is the agent image's own binary, the same version as the agent's server. An init container copies it, with the libraries it needs, when the pod starts. A small `opencode` wrapper comes first on the IDE's `PATH`. It selects the server connection syntax for that binary version and connects to the agent's running server, so the IDE and web UI share sessions and the IDE never starts a second server on the agent's data:

- OpenCode v1 uses `opencode attach http://127.0.0.1:4096`;
- OpenCode v2 uses `opencode --server http://127.0.0.1:4096`.
- On v1, `opencode attach --session <id>` and `opencode attach --continue` connect to an existing session on the agent's server.
- On v2, the wrapper maps `opencode attach --session <id>` and `opencode attach --continue` to `opencode --server http://127.0.0.1:4096` with the same session option.
- `opencode run "<prompt>"` uses the same server, adding `--attach` for v1 or `--server` for v2;
- the wrapper detects versions with or without a leading `v`; unknown output uses the v2 command;
- an explicit URL passed to `opencode attach <url>` is used as the v2 `--server` URL;
- explicit `--server` options on v2 are passed through;
- `opencode serve`, `web`, `acp` and `pr`, and a new TUI with arguments (a directory, `--model` and so on) are refused with a message, because each starts its own server;
- read-only and management commands pass through: `--version`, `--help`, `models`, `stats`, `session`, `export`, `import`, `providers`/`auth`, `mcp`, `agent`, `plugin`, `debug`, `db`, `generate`, `github`, `console`, `upgrade`, `uninstall`.

After a restart of the agent's opencode server, an attached terminal loses its connection: run `opencode` again. The official OpenCode VS Code extension isn't supported: it starts its own server (`opencode --port <n>`), which the wrapper refuses. Use the IDE's terminal.

If the agent image has no usable opencode binary (for example a custom image with npm's Node launcher instead of the standalone binary), the agent starts as usual and `opencode` in the IDE prints "opencode isn't available in the IDE: the agent image … has no compatible opencode binary (…)" with the reason.

Admins can configure the code-server image, standard resources, and inherited-mode resources on the Harness page under **Capabilities → code-server IDE → Fleet settings**.

## See also

- [External URLs](../external-urls.md): setting up the code-server hostname
