# The `ah` CLI

`ah` is a convenience client for the AgentHive REST API. It authenticates
with the same API keys, understands the same scopes, and speaks the same
routes — it just handles authentication, long-poll waits, and table output
so you don't have to. **The CLI is not a security boundary:** the key's
scope is enforced by the server, not the client.

## Authentication

`ah` finds its connection settings in this order:

| Setting | Priority |
|---|---|
| URL | `--url` flag, then `AGENTHIVE_URL` |
| API key | `--key-file` flag, then the in-pod key file (`/etc/agenthive/access/api-key`), then `AGENTHIVE_API_KEY` |
| CA bundle | `--ca-file` flag, then `AGENTHIVE_CA_FILE` |

The URL is required for every command except `install` and `version`
(which will still try to check the server version if it can reach one).
The API key is required for all commands except `version` and `install`.

**`--json`** prints raw JSON instead of formatted tables. Use it when
parsing output in scripts.

## Downloading

AgentHive serves `ah` builds at `GET /downloads/ah/{platform}` and
`GET /downloads/ah/SHA256SUMS`. These routes require no authentication and
serve the same version as the server. Available platforms:

- `linux-amd64`
- `darwin-amd64`
- `darwin-arm64`

On macOS, use `curl` (not a browser) to download:

```sh
curl -fsS https://agenthive.example.com/downloads/ah/darwin-arm64 -o ah-darwin-arm64
curl -fsS https://agenthive.example.com/downloads/ah/SHA256SUMS -o SHA256SUMS
```

Check the checksum:

```sh
sha256sum -c SHA256SUMS --ignore-missing
```

In `auth.mode: proxy`, the authenticating proxy must let these routes
through. For oauth2-proxy: `--skip-auth-route=GET=^/downloads/ah/`.

## In agent pods

Agent pods with the AgentHive access capability have `ah` installed at
`/opt/agenthive/cli/ah` on `PATH`. The key file is at
`/etc/agenthive/access/api-key`. The `ah-install` init container copies
the binary from the AgentHive image into that directory.

## Commands

### `ah me`

Show the caller's identity (subject, role, and authentication method).

```
ah me
subject: local:alice
role: admin
auth: local
```

### `ah limits`

Show resource limits. In an agent pod (when `AGENTHIVE_INSTANCE_ID` is set),
shows the parent's child limit and current children count. With a personal
key, shows the owner's agent quota.

```
ah limits
maxChildren: 3
children: 1
```

Outside an agent pod:

```
ah limits
agents: 2
agentLimit: 10
```

### `ah attachable [kind]`

List attachable resources available to the current key. Without arguments,
shows all kinds. With a kind argument, shows only that kind.

Supported kinds: `credentials`, `repositories`, `saved-configs`,
`custom-skills`, `llm-endpoints`, `capabilities`, `toolbox-images`.

```
ah attachable credentials
Credentials (3):
ID    Name              Kind  Keys          Description
abc   GitHub token      env   GH_TOKEN      Push branches, open PRs
def   deploy-key        ssh   -             Clone and push
ghi   registry-login    reg   -             Push to ah-test
```

### `ah templates`

List available agent templates.

```
ah templates
ID    Name           BuiltIn  Description
tpl-abc   Developer      true     General-purpose coding agent
tpl-def   Orchestrator   true     Creates child agents
```

### `ah get <id>`

Show an agent summary: ID, name, phase, owner, agent type, mode, and
(task-specific fields when applicable).

```
ah get abc123
id: abc123
name: dev-worker
phase: Running
owner: local:alice
agentType: claude
mode: persistent
```

### `ah create`

Create an agent. Two modes:

**From a JSON file** (`-f`):

```
ah create -f agent.json
ah create -f -   # read from stdin
ah create -f agent.json --check   # validate without creating
```

**From a template** (`--template`):

```
ah create --template tpl-abc --name my-agent --param model=claude-sonnet-4-20250514
```

With `--param`, keys starting with `credentials.` are treated as credential
IDs. The command prints the new agent's ID on success.

### `ah wait <id>...`

Wait for one or more agents to finish. Long-polls with `?wait=290` by
default. Prints a table as each agent completes.

```
ah wait abc123 def456
ID       STATUS     HANDOFF  TOOK
abc123   Succeeded  yes      2m15s
def456   Failed     no       45s
```

Flags:
- `--task TASKID` — wait for a specific task on a persistent agent
- `--timeout DURATION` — maximum total wait time (default 1h)
- `--poll SECONDS` — seconds the server holds each request (1-300, default 290)

Behind an ingress or Gateway with a 60-second read timeout, use
`--poll 55`. If `ah wait` receives a 502 or 504 from a proxy cutting a
longer poll, it automatically drops to 55-second polls.

Up to 5 agents can be waited on concurrently. At most 5 waits per API key
are allowed by the server.

### `ah handoff <id>`

Show the handoff state and body for a task-mode agent, or use `--task` for
a specific task on a persistent agent.

```
ah handoff abc123
state: submitted
outcome: completed

Tests pass. Branch feature/abc opened.
```

### `ah logs <id>`

Show instance or task logs. By default, handoff markers are hidden (a note
is shown instead). Use `--raw` to include them.

```
ah logs abc123
ah logs abc123 --task task123
ah logs abc123 --tail 50
ah logs abc123 --raw
```

### `ah task <id>`

Start a task on a persistent agent.

**From a JSON file:**

```
ah task abc123 -f task.json
```

**Inline:**

```
ah task abc123 --instructions "Run the tests" --handoff "Test results and blockers"
```

Prints the new task ID on success.

### `ah tasks <id>`

List tasks for a persistent agent.

```
ah tasks abc123
ID       Status     Continuable
task123  Succeeded  true
task456  Running    false
```

### `ah delete <id>`

Delete an agent. Prints the agent ID on success.

```
ah delete abc123
abc123
```

### `ah version`

Show client and server versions. Does not require authentication for the
client version; tries the server if `--url` is set.

```
ah version
ah v0.9.5
server v0.9.5
```

### `ah install --to <dir>`

Copy the `ah` binary into a directory. Used by the `ah-install` init
container in agent pods to place the CLI at `/opt/agenthive/cli/ah`.
Requires no server connection or authentication.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success |
| 1 | Server error, network error, or non-success HTTP status |
| 2 | Usage error: missing arguments, bad flags, missing URL or key |

## Deviations from the approved plan

The issue (#1186) mentions renaming a shell helper `ah()` to `ahapi()` in
API guides. No `ah()` function exists in the current codebase — the helper
in `delegating-to-child-agents.md` is named `api_curl()`, which does not
clash with the `ah` binary. No renaming was needed.
