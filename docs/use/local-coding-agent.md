# Use AgentHive from your local coding agent

Run agents on an AgentHive server from a coding agent on your own machine,
using a personal API key. The local agent creates, monitors, and cleans up
agents on the server — useful for delegating work without keeping a browser
tab open.

## What the skill does

The skill is a single Markdown file ([source on GitHub](https://github.com/vadimzharov/agenthive/blob/main/skills/agenthive/SKILL.md))
that teaches your local agent how to call the AgentHive API. It:

- Gives agents recognizable names (with a prefix such as `local-`) and deletes
  only agents it created. It asks before stopping, editing, or deleting any
  other agent.
- Limits how many agents run at once (at most 3 concurrent) and cleans up
  finished task agents after reading their results.
- Waits for task completion with `?wait` and repeats, with at most five
  waits at once per API key (the server returns 429 if exceeded). Through an
  ingress or Gateway it waits at most 55 seconds per call, unless the proxy's
  read timeout is longer; the server accepts up to 300.
- Reads `AGENTHIVE_URL` and `AGENTHIVE_API_KEY` from the environment. Never
  prints the key.
- Checks the owner's agent quota before creating agents.

## Personal key vs an agent's own key

A personal API key (created on the **API keys** page) differs from the
instance-scoped key that an agent inside AgentHive receives with the
AgentHive access capability:

| | Agent inside AgentHive (AgentHive access) | Local agent with a personal key |
|---|---|---|
| **Can reach** | Only its own child agents | Every agent its owner can see, including existing persistent ones |
| **Agents it creates** | Children, deleted with the parent | Normal agents with no parent |
| **Cleanup** | Finished task children are deleted after the fleet's TTL (24 h by default) | None — delete agents yourself when done |
| **Concurrent limit** | Max concurrent children (set in the parent's capability) | No server-side limit (the skill defaults to 3) |
| **Connection settings** | Preset by AgentHive | Set by you (`AGENTHIVE_URL`, `AGENTHIVE_API_KEY`) |

## 1. Create an API key

Go to the **API keys** page on your AgentHive server and create a key with
**full** scope and an expiry date. See [API keys](api-keys.md).

**Copy the key value now.** It is shown once and never returned by the API again.
Store it outside any repository — in a password manager or a file with
restricted permissions.

**Note:** API keys do not exist when AgentHive runs with `auth.mode: none`.
This skill requires `auth.mode: local`, `auth.mode: oidc`, or `auth.mode: proxy`.

## 2. Install the skill

The skill is a single Markdown file. Place it in your agent's skill folder
so the agent loads it automatically. Use the version that matches your
AgentHive server, not the latest `main` (which may describe features your
server does not have yet).

Find your server's version and download the matching skill:

```sh
VERSION=$(curl -sS https://agenthive.example.com/api/version | jq -r .version)
```

On a release, `GET /api/version` returns the tag (e.g. `v0.8.7`); for a
development build (`sha-…`) use the branch name (`VERSION=main`) instead.
If `jq` is not available, pipe the output through `grep -o '"version":"[^"]*"' | cut -d'"' -f4`.

**Claude Code** (`~/.claude/skills/`):

```sh
mkdir -p ~/.claude/skills/agenthive
curl -sS -o ~/.claude/skills/agenthive/SKILL.md \
  "https://raw.githubusercontent.com/vadimzharov/agenthive/${VERSION}/skills/agenthive/SKILL.md"
```

**Codex CLI** (`~/.agents/skills/`):

```sh
mkdir -p ~/.agents/skills/agenthive
curl -sS -o ~/.agents/skills/agenthive/SKILL.md \
  "https://raw.githubusercontent.com/vadimzharov/agenthive/${VERSION}/skills/agenthive/SKILL.md"
```

**OpenCode** (`~/.config/opencode/skills/`):

```sh
mkdir -p ~/.config/opencode/skills/agenthive
curl -sS -o ~/.config/opencode/skills/agenthive/SKILL.md \
  "https://raw.githubusercontent.com/vadimzharov/agenthive/${VERSION}/skills/agenthive/SKILL.md"
```

## 3. Set the connection variables

In the shell where you start your coding agent, set:

```sh
export AGENTHIVE_URL=https://agenthive.example.com
printf 'API key: '; read -rs AGENTHIVE_API_KEY; echo; export AGENTHIVE_API_KEY
```

The `read -s` keeps the key out of your shell history and terminal logs.

If your server uses a private CA, also set:

```sh
export AGENTHIVE_CA_FILE=/path/to/ca.crt
```

Check the connection:

```sh
curl -sS ${AGENTHIVE_CA_FILE:+--cacert "$AGENTHIVE_CA_FILE"} \
  "$AGENTHIVE_URL/api/version" -H "Authorization: Bearer $AGENTHIVE_API_KEY"
curl -sS ${AGENTHIVE_CA_FILE:+--cacert "$AGENTHIVE_CA_FILE"} \
  "$AGENTHIVE_URL/api/quota" -H "Authorization: Bearer $AGENTHIVE_API_KEY"
```

## 4. Install the `ah` CLI

The skill drives AgentHive through `ah`, a small command-line client. Your
AgentHive server serves the build that matches its version, for Linux
(`linux-amd64`) and macOS (`darwin-arm64` for Apple silicon,
`darwin-amd64` for Intel). Download it with `curl`: macOS blocks a binary
downloaded in a browser.

```sh
curl -fsSL ${AGENTHIVE_CA_FILE:+--cacert "$AGENTHIVE_CA_FILE"} -o ah-darwin-arm64 "$AGENTHIVE_URL/downloads/ah/darwin-arm64"
curl -fsSL ${AGENTHIVE_CA_FILE:+--cacert "$AGENTHIVE_CA_FILE"} -o SHA256SUMS "$AGENTHIVE_URL/downloads/ah/SHA256SUMS"
shasum -a 256 -c --ignore-missing SHA256SUMS   # Linux: sha256sum -c --ignore-missing SHA256SUMS
chmod +x ah-darwin-arm64 && mv ah-darwin-arm64 ~/.local/bin/ah
ah version && ah me && ah limits
```

`ah version` shows the CLI's version, the server's AgentHive version and,
when available, the CLI version shipped by that server. It warns only when
the CLI versions differ. `ah me` and `ah limits` check your key and show your
agent quota. If your AgentHive signs in through an authenticating proxy and
the download returns a login page, ask your admin to let the download links
through (see
[Sign-in](../admin/sign-in.md#proxy-settings-agenthive-needs)). The
[CLI reference](../reference/cli.md) lists every command.

## 5. Example prompts

Start your coding agent in the shell where you set the variables (`claude`,
`codex` or `opencode`) and ask it in plain words; it loads the skill when the
request is about AgentHive. To run one prompt non-interactively, pass it on the
command line: `claude -p "<prompt>"`, `codex exec "<prompt>"` or
`opencode run "<prompt>"`.

**One-shot task** — create an agent, give it work, and read the result:

> Create a task agent that reviews the latest changes on the `main` branch
> of `github.com:org/repo`. Attach the SSH credential for that repo and a
> saved config for Codex. Ask it for a handoff with a summary of findings.
> Wait for it to finish, read the handoff, then delete the agent.

**Task on an existing persistent agent** — run work on an agent that's
already running:

> Find the persistent agent named `dev-worker`. Run a task on it that
> implements issue #42 in the cloned repository. Wait for the task to
> finish and show me the handoff.

## Notes

- **Version matching.** The skill on `main` may describe features your
  server does not have yet. Always download the skill from the tag that
  matches your server's version. The `ah` binary is built at the same
  version as the AgentHive server it is downloaded from.

- **Privileges.** A `full`-scope API key has all of its owner's rights,
  including admin rights if the owner is an admin. For shared servers,
  create a separate non-admin user and use their key instead — they can
  only see their own agents and anything shared with them.

- **Quota.** The owner's agent quota limits how many agents can exist at
  once. The skill reads `GET /api/quota` to check available capacity
  before creating agents.

- **No cleanup.** Agents created with a personal key are normal agents
  with no parent and no automatic cleanup. Delete them when you are done.
