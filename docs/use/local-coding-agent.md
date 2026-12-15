# Use AgentHive from your local coding agent

Run agents on an AgentHive server from a coding agent on your own machine,
using a personal API key. The local agent creates, monitors, and cleans up
agents on the server — useful for delegating work without keeping a browser
tab open.

## 1. Create an API key

Go to the **API keys** page on your AgentHive server and create a key with
**full** scope and an expiry date. See [API keys](../admin/users-and-access.md#api-keys).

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

Find your server's version:

```sh
curl -sS https://agenthive.example.com/api/version | jq -r .version
```

On a release, `GET /api/version` returns the tag; for a development build use
the matching commit. Then download the matching skill:

```sh
VERSION=v0.8.7
```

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

## 4. Example prompts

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
  matches your server's version.

- **Privileges.** A `full`-scope API key has all of its owner's rights,
  including admin rights if the owner is an admin. For shared servers,
  create a separate non-admin user and use their key instead — they can
  only see their own agents and anything shared with them.

- **Quota.** The owner's agent quota limits how many agents can exist at
  once. The skill reads `GET /api/quota` to check available capacity
  before creating agents.

- **No cleanup.** Agents created with a personal key are normal agents
  with no parent and no automatic cleanup. Delete them when you are done.
