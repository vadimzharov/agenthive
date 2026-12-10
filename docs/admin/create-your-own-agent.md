# Create your own agent

An agent definition tells AgentHive how to install and run a coding-agent CLI,
which files and settings it needs, and how it handles interactive and task
sessions. Admins can add definitions on the **Agents** tab of the
[Harness page](harness-page.md#agent-definitions), then select them in the
agent creation dialog.

## Start from a built-in definition

Copy a built-in definition from `internal/agentseeds/seeds/` (for example,
`claude.yaml`) and change its `metadata.name`, display text, installation,
home paths and commands. A definition name is a lowercase Kubernetes
resource name; the name becomes the agent type ID. For a from-scratch
definition, use the [AgentDefinition field reference](../reference/agent-definition.md)
and keep only the fields your CLI needs.

Choose exactly one installation method:

- `install.image`: run the CLI from a container image that already includes
  it. Set `user.name` and `user.home` to the image's non-root user and home.
- `install.npm` with `install.baseImage`: AgentHive installs an npm package
  into the agent's data volume. Pin an exact `version` and its `sha512-...`
  integrity string. `bin` selects the command when the package exposes more
  than one. `ignoreScripts` controls npm lifecycle scripts; leave scripts
  enabled when the package needs them to install its executable.

The npm registry is configured in fleet settings. The agent pod needs network
access to that registry during installation. AgentHive runs the package and
commands from your definition inside each agent pod, so review and pin these
inputs carefully (see the [security reference](../reference/security.md)).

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

Open the Harness page, choose **Agents**, select a custom definition or add
one, and edit its YAML. **Validate** checks the fields and renders example
persistent and task agent configuration to catch template errors. Fix every
reported diagnostic, then choose **Save**. The definition appears in the
Create dialog when it is valid and supports the selected mode.

After changing a definition, existing agents may show **Update available**.
Use Update on those agents to apply the new definition. A custom definition
cannot be deleted while agents use it; the delete response identifies the
agents still using it. Delete or change those agents first.

The built-in definitions are good complete examples: Claude Code demonstrates
an npm-installed CLI, gateway environment, setup script and task sessions.
For a minimal image-based definition, adapt the opencode seed. The
`TestCustomDefinitionRendersGenericPod` test also exercises a copied Claude
definition with a new ID and home directory.
