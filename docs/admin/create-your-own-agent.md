# Create your own agent

An agent definition tells AgentHive how to install and run a coding-agent CLI,
which files and settings it needs, and how it handles interactive and task
sessions. Admins can add definitions on the **Agents** tab of the
[Harness page](harness-page.md#agent-definitions), then select them in the
agent creation dialog.

## Start from a built-in definition

Open the Harness page and choose **Agents**. Select a built-in definition to
copy its YAML, then choose **New agent** and paste it into the editor. Change
`metadata.name` to a unique lowercase name and update the display text and
all user and home paths. The example below is a complete Claude Code
`AgentDefinition` based on the built-in `claude` definition, changed to use
`my-claude` and `/home/my-claude`:

```yaml
apiVersion: agenthive.io/v1alpha1
kind: AgentDefinition
metadata:
  name: my-claude
spec:
  displayName: My Claude Code
  hiveLabel: MC
  summary: Anthropic's terminal coding agent.
  install:
    npm:
      package: "@anthropic-ai/claude-code"
      version: "2.1.337"
      integrity: "sha512-JuH7xI6IzMtpOGblBFQMN9kAWw9WHT5HV8qkg2ITNAjV/57NdLyGASQAfm01lNDl5tnRcP1DHnB+m+sVmQ4GCw=="
      bin: claude
    baseImage: node:22-alpine
  user: {name: my-claude, home: /home/my-claude}
  paths:
    config: /home/my-claude/.claude
    data: /home/my-claude/.cache
    uploads: /home/my-claude/.cache/agenthive-uploads
    skills: /home/my-claude/.claude/skills
    skillsMount: folder
  saveConfig:
    enabled: true
    excludes: [./lost+found, ./backups]
  env:
    - {name: CLAUDE_CONFIG_DIR, value: /home/my-claude/.claude}
    - {name: GIT_CONFIG_GLOBAL, value: /home/my-claude/.claude/.gitconfig}
  llm:
    keyEnv: ANTHROPIC_API_KEY
    env:
      - {name: ANTHROPIC_BASE_URL, value: "{{ .llm.baseUrl }}"}
      - {name: ANTHROPIC_MODEL, value: "{{ .llm.defaultModel }}", omitEmpty: true}
  setup: |
    mkdir -p /home/my-claude/.claude /home/my-claude/.cache
  interactive:
    terminal: {command: [claude, --add-dir, "$AGENTHIVE_UPLOADS_DIR"]}
  task:
    command: [claude, -p, --dangerously-skip-permissions]
    session:
      generate: uuid
      startArgs: {position: end, args: [--session-id, "{{ .sessionId }}"]}
      resumeArgs: {position: end, args: [--resume, "{{ .sessionId }}"]}
    output: text
  resources:
    requests: {cpu: 250m, memory: 512Mi}
    limits: {memory: 2Gi}
  modes: [persistent, task]
```

The npm package and version are pinned to the built-in definition; use
**Validate** after editing to catch invalid values or template errors. To
create the same definition through the API, send the equivalent JSON object
as the request body to `POST /api/agent-definitions`; the endpoint is
admin-only. See the [API reference](../api/index.md).

The example shortens the built-in `setup` script to the directory setup; the
built-in one also migrates Claude sessions when the working directory
changes.

Choose exactly one installation method:

- `install.image`: run the CLI from a container image that already includes
  it. Set `user.name` and `user.home` to the image's non-root user and home.
  For a private image, admins can set the optional `install.pullCredential`
  to a registry credential configured on the Harness page.
- `install.npm` with `install.baseImage`: AgentHive installs an npm package
  into the agent's data volume. Pin an exact `version` and its `sha512-...`
  integrity string. `bin` selects the command when the package exposes more
  than one. `ignoreScripts` controls npm lifecycle scripts; leave scripts
  enabled when the package needs them to install its executable.

The npm registry is configured in fleet settings. The agent pod needs network
access to that registry during installation. AgentHive runs the package and
commands from your definition inside each agent pod, so review and pin these
inputs carefully (see the [security reference](../reference/security.md)).

For Claude Code, Codex CLI, and pi, administrators can instead build an agent
image from the built-in recipe and set it as the definition's image override
on the [Images page](images.md#agent-images). The image build verifies the
pinned package integrity. The CLI is then available on PATH without an npm
download when the agent starts. This can support **Restricted** egress when
the agent has no route to npm. Changing the definition's pinned CLI version
requires building and applying a new override.

## Define the agent's behavior

Set `modes` to `persistent`, `task`, or both. `interactive.terminal.command`
starts the command users interact with in the terminal. For a web interface,
set `interactive.web.command` and its listening `port`; optionally provide a
password environment variable and a terminal command nested under `web`.
Persistent agents can use these interactive surfaces.

`setup` is a shell script run during startup before the interactive or task
command. Use it for agent-specific directory setup or migration. Keep it
repeatable: it runs again when the pod starts.

For task mode, provide `task.command` as an argument array. AgentHive appends
the task instructions to this command as `-- "$AGENT_TASK_INSTRUCTIONS"`, so
the CLI must accept its prompt after `--`. If the CLI supports continuing
sessions, configure `task.session` to generate or capture a session ID and
set the start and resume arguments. A `task.session` block marks the
definition as able to continue tasks (`canContinue`). Set `task.output` to
`text` for captured text output, or `adapter` when an adapter extracts it.

## Choose paths, saved config and files

`user.home` and `paths.config`, `paths.data`, and `paths.uploads` are absolute
paths inside the agent container. Config and data are persistent for
persistent agents and temporary for task agents; the workspace is managed
separately. Set `paths.skills` when the CLI loads skills from a known folder.
Use `paths.skillsMount` to choose whether each skill is delivered as a folder
or individual files. This lets capability-provided skills reach compatible
agents.

`saveConfig.enabled` allows users to save and restore the config directory.
Use `saveConfig.excludes` for paths that should not be captured. Saved configs
are compatible with this definition by default; `compatibleWith` lists other
definition IDs that can restore the same format. Excluded paths are omitted
from saved config snapshots, not erased from a running agent.

Use `files` to create definition-managed files. `overlay` mounts read-only
content, `seed` copies content only when the destination is missing, and
`replace` copies content at every start. `seed` and `replace` changes persist
only when the destination is on persistent storage. A file can use literal
`content` or adapter-provided content, but not both. See the reference for
template values available in file content and environment values.

## Connect LLM gateway settings

The optional `llm` block describes how the selected gateway is passed to your
CLI. Set `keyEnv` to the environment variable that receives the gateway key,
then use `llm.env` entries to render the base URL or model settings expected
by the CLI. For example:

```yaml
llm:
  keyEnv: MY_AGENT_API_KEY
  env:
    - name: MY_AGENT_BASE_URL
      value: "{{ .llm.baseUrl }}"
    - name: MY_AGENT_MODEL
      value: "{{ .llm.defaultModel }}"
      omitEmpty: true
```

`requiresModel` marks definitions that need a selected model. The built-in
definitions show working examples of gateway configuration for their CLIs.

## Validate and use the definition

On the Harness page, choose **Agents**, then **New agent**. Paste the
complete definition, choose **Validate**, fix any reported diagnostics, and
choose **Save**. Then open the Create dialog and create an agent from the new
definition. **Validate** checks the fields and renders example persistent
and task agent configuration to catch template errors. The definition appears
under **More** in the Create dialog when it is valid and supports the selected
mode.

After changing a definition, existing agents may show **Update available**.
Use Update on those agents to apply the new definition. A custom definition
cannot be deleted while agents use it; the delete response identifies the
agents still using it. Delete those agents first.

The built-in definitions are good complete examples: Claude Code demonstrates
an npm-installed CLI, gateway environment, setup script and task sessions.
For a minimal image-based definition, adapt the opencode seed. The
[Hermes Agent example](example-hermes-agent.md) shows a complete custom
definition for a Debian-based agent image, including PATH setup, config
seeding, and task mode. The
`TestCustomDefinitionRendersGenericPod` test also exercises a copied Claude
definition with a new ID and home directory.

**Notes on image-based definitions:**

- **PATH:** If the CLI is installed outside a standard directory such as
  `/usr/local/bin`, list its directory under `install.extraPath`, for example
  `extraPath: [/opt/hermes/bin]`. AgentHive appends these entries after its
  runtime and npm CLI directories and before toolbox and system directories.
  It also sets `AGENTHIVE_PATH`, so terminal login shells get the same PATH.
  This avoids a PATH setup script. Kubernetes does not preserve an image's
  `ENV PATH` when AgentHive sets the container environment.
- **Toolbox compatibility:** The agent-tools toolbox is Alpine-based (musl libc).
  It is incompatible with Debian-based agent images (glibc). Do not enable the
  `toolbox` capability for agents whose image uses glibc.
- **Config directory ownership:** The `config` volume mount root is
  root-owned. If the agent checks directory ownership, set its config
  path to a **subdirectory** under the mount (e.g. `$HOME/.agent/home`)
  and create it with `mkdir -p` in the `setup` script — the subdirectory
  will be owned by the agent user. For files that must be user-owned,
  use the `setup` script rather than the `files` section.
