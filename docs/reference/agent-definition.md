# AgentDefinition reference

An AgentDefinition describes how AgentHive installs and runs one coding-agent
CLI. Admins can edit definitions on the Harness page or manage them through
the administration API. The schema is defined in `api/v1alpha1/agentdefinition_types.go`
and the AgentDefinition CRD; validation and defaults are implemented in
`internal/agentseeds/seed.go` and `internal/instances/`.

For a guided example, see [Create your own agent](../admin/create-your-own-agent.md).

## Definition metadata

| Field | Required | Meaning and validation |
|---|---|---|
| `metadata.name` | Yes | Unique resource name and agent type ID. Built-in IDs are `opencode`, `claude`, `codex` and `pi`; custom IDs must be distinct. |
| `spec.displayName` | Yes | Non-empty name shown in the agent type picker. |
| `spec.hint` | No | Optional short, agent-specific help shown in the Create picker. |
| `spec.summary` | Yes | Non-empty short description shown in the picker. |
| `spec.description` | No | Longer description for the definition catalog. |
| `spec.hiveLabel` | No | Short label for the Hive view; at most six characters in the CRD. |
| `spec.icon` | No | SVG text, valid UTF-8, at most 8 KiB. Script, foreignObject, event-handler attributes and HTTP(S) references are rejected. |
| `spec.adapter` | No | Empty or `opencode`. Other values are rejected. The adapter enables adapter-specific file and session handling. |
| `spec.modes` | Yes | One or both of `persistent`, `task`; at least one is required. |
| `spec.resources` | No | Default Kubernetes resource requests and limits for agents created from this definition. Resource settings on an individual agent take precedence. |

## Install and identity

`spec.install` must select exactly one method:

| Field | Meaning and validation |
|---|---|
| `install.image` | Container image containing the CLI. Use this alone for image-based installation. |
| `install.pullCredential` | Optional registry credential ID used to pull `install.image`; admins select an eligible credential. |
| `install.npm` | npm package installation settings; requires `install.baseImage` and excludes `install.image`. |
| `install.baseImage` | Image used to run and install the npm CLI. Required with `install.npm`. |
| `install.npm.package` | Required package name. |
| `install.npm.version` | Required exact semantic version; ranges, `latest`, and spaces are rejected. |
| `install.npm.integrity` | Required `sha512-` Subresource Integrity digest. |
| `install.npm.bin` | Optional executable name. |
| `install.npm.ignoreScripts` | Optional; defaults to false. When true, npm lifecycle scripts are disabled. |
| `install.extraPath` | Optional list of at most 10 absolute directories, each at most 256 characters. Entries cannot contain colons, whitespace, expansions, `..` path segments, or duplicates. |
| `user.name` | Non-root user name expected by the image. |
| `user.home` | Required normalized absolute path; cannot be `/`. |

For npm installs, the package is downloaded from the configured npm registry,
verified against the integrity value, and installed on the data volume. The
registry must be reachable from agent pods. Under **Restricted** egress,
npm-installed agents (Claude Code, Codex, pi) need a preset that reaches
the npm registry; image-based agents (opencode) do not. See
[Agent egress presets](../admin/network.md#agent-egress-presets).

## Paths and saved config

`install.extraPath` directories are appended after AgentHive's runtime and
npm CLI bin directories and before toolbox and standard system directories.
The same PATH is stored in `AGENTHIVE_PATH` for terminal login shells. This is
useful when an image installs its CLI outside a standard directory; Kubernetes
does not retain the image's `ENV PATH` after AgentHive sets `PATH`.

| Field | Default | Validation and behavior |
|---|---|---|
| `paths.config` | None | Required normalized absolute path; cannot be `/` or under `/proc/`. Persistent for persistent agents. |
| `paths.data` | None | Required normalized absolute path; cannot be `/` or under `/proc/`. Persistent for persistent agents. |
| `paths.uploads` | None | Required normalized absolute path; cannot be `/` or under `/proc/`. |
| `paths.skills` | Empty | Optional normalized absolute path; cannot be under `/proc/`. Enables delivery of capability skills at this location. |
| `paths.skillsMount` | `folder` | Optional `folder` or `files`; chooses the shape used to deliver skills. |
| `saveConfig.enabled` | False | Allows users to save the config directory as a reusable snapshot. |
| `saveConfig.excludes` | Empty | Paths omitted from saved config snapshots. |
| `saveConfig.compatibleWith` | Empty | Other definition IDs allowed to restore this definition's saved config format. |

Task agents use temporary config and data storage unless a saved config is
restored. Workspace storage is managed separately from these definition paths.

## Environment and files

`env` and `llm.env` are lists of `{name, value, omitEmpty}` entries. `name`
and `value` are required. Values are rendered as Go templates; when
`omitEmpty` is true, an empty rendered value is not added to the environment.

`files` is a list of managed files:

| Field | Meaning and validation |
|---|---|
| `path` | Required normalized absolute destination. Duplicate paths and paths under `/etc/agenthive` are rejected. |
| `mode` | Required `overlay`, `seed`, or `replace`. |
| `content` | Template text; provide this or `fromAdapter`, exactly one. Static content is limited to 900 KiB total. |
| `fromAdapter` | When true, content comes from the configured adapter; requires `adapter`. |

`overlay` is read-only mounted content, `seed` copies only when missing, and
`replace` copies at each start. Edits to copied files persist only if their
destination is on persistent storage. File content and environment values
support these template functions: `quote`, `default`, `toJson`, `toYaml`,
`lower`, `upper`, and `trunc`.

Available template data:

| Expression | Value |
|---|---|
| `.instance.id` | Agent's stable ID. |
| `.instance.name` | Agent's display name. |
| `.instance.mode` | `persistent` or `task`. |
| `.instance.timezone` | AgentHive's configured instance timezone. |
| `.llm.enabled` | Whether a gateway was selected. |
| `.user.name`, `.user.home` | Definition's user settings. |
| `.paths.config`, `.paths.data`, `.paths.uploads`, `.paths.skills`, `.paths.skillsMount` | Definition's configured paths and skill delivery mode. |
| `.llm.baseUrl` | Selected gateway base URL, or empty when none is selected. |
| `.llm.keyEnv` | The configured gateway key environment variable name, or empty. |
| `.llm.defaultModel` | Selected default model, or empty when none is selected. |
| `.llm.models` | Selected model list. |

## LLM settings and startup

| Field | Default | Meaning |
|---|---|---|
| `llm.keyEnv` | Empty | Environment variable name that receives the selected gateway key. |
| `llm.requiresModel` | False | Indicates that a model must be selected for this definition. |
| `llm.env` | Empty | Additional environment entries rendered with the template data above. |
| `setup` | Empty | Shell script run during startup before the agent command. |

## Declared egress

A capability definition can declare the outbound connections its agent
needs. These are **internal connections**: always allowed under **Restricted**
egress, regardless of the agent's presets. The `agent.egress` field lists
them:

| Field | Meaning |
|---|---|
| `agent.egress[].to.kubeAPIServer` | Allow the agent to reach the kube-apiserver. Requires a port. |
| `agent.egress[].to.selector` | A namespace selector (and optional pod selector) for in-cluster services. |
| `agent.egress[].to.cidr` | A CIDR block for external services. |
| `agent.egress[].to.hosts` | Host names (Cilium only). One or more DNS names per entry. |
| `agent.egress[].ports[]` | Required. One or more `{protocol, port}` entries. |

Exactly one target kind (`kubeAPIServer`, `selector`, `cidr`, or `hosts`)
must be set per entry. Host names are enforced by Cilium's `toFQDNs` and
are skipped on non-Cilium clusters. The Telegram capability, for example,
declares `api.telegram.org` plus 14 CIDR blocks. The k8s-awareness
capability declares no egress.

Environment entries under `env` and `llm.env` are rendered from template
data. The gateway key itself is supplied from the attached credential and is
not exposed by definition reads.

## Interactive and task commands

| Field | Meaning |
|---|---|
| `interactive.terminal.command` | Argument array for the persistent interactive terminal command. |
| `interactive.web.command` | Argument array for the web interface command. |
| `interactive.web.port` | Port used by the web interface. |
| `interactive.web.passwordEnv` | Optional environment variable name for its password. |
| `interactive.web.terminal.command` | Optional terminal command paired with the web interface. |
| `interactive.wake.sessionEnv` | Environment variable that contains the interactive session ID. |
| `interactive.wake.check` | Command that exits 0 for an open session, 3 for a closed session, and another code on error. |
| `interactive.wake.send` | Optional command that sends the answer to an open session. |
| `interactive.wake.resume` | Command that resumes a closed session. |
| `task.command` | Required argument array when `task` is configured; supports template values. AgentHive appends `-- "$AGENT_TASK_INSTRUCTIONS"` when it runs the command, so the CLI must accept a prompt after `--`. |
| `task.output` | Empty (default behavior), `text`, or `adapter`; other values are rejected. The opencode adapter requires `adapter`. |
| `task.session.generate` | Generate a session identifier using the supported strategy (the built-in Claude definition uses `uuid`). |
| `task.session.fromOutput` | Regular expression with exactly one capture group used to extract a session identifier. |
| `task.session.fromAdapter` | Obtain the session identifier from the adapter; requires `adapter`. |
| `task.session.startArgs`, `task.session.resumeArgs` | Optional argument placement and values for starting or resuming a session. Args support templates. |

Commands under `interactive.wake` receive the session ID as
`AGENTHIVE_WAKE_SESSION` and the answer as `AGENTHIVE_WAKE_MESSAGE`. AgentHive
stages answer text through stdin into a private file; it does not interpolate
the text into a command string. A definition with `send` uses it for an open
session. A definition without `send` leaves an open session waiting for the
agent's own `ah answer` command to finish. When the session is closed,
`resume` starts the same session with the answer.

For example, a definition can use a CLI's own resume command:

```yaml
interactive:
  wake:
    sessionEnv: CODEX_THREAD_ID
    check: [/bin/sh, -c, 'flock -n "$HOME/.codex/thread-writer-locks/$AGENTHIVE_WAKE_SESSION.lock" -c true && exit 3 || exit 0']
    send: [codex, queue, --thread, "$AGENTHIVE_WAKE_SESSION", --message, "$AGENTHIVE_WAKE_MESSAGE"]
    resume: [codex, resume, "$AGENTHIVE_WAKE_SESSION", "$AGENTHIVE_WAKE_MESSAGE"]
```

When `task.session` is present, the definition advertises task continuation
as available (`canContinue`). Exactly one of `generate`, `fromOutput`, or
`fromAdapter` is required. Argument `position` is empty, `end`, or
`afterFirst`. `startArgs` are appended to `task.command` for a new task, and
`resumeArgs` are appended for a continued task; either may be omitted. If
omitted, AgentHive runs `task.command` without adding session-specific
arguments, so the CLI must support the configured command behavior for
continuation (for example, by using the session ID template in `task.command`).

## Validation and defaults

Validation combines CRD schema checks with server-side definition checks.
The Harness page's **Validate** action also renders sample persistent and
task agent configuration and reports template-render failures before saving.
Important server-side rules include normalized absolute paths, unique file
destinations, valid mode and adapter values, exact npm versions and valid
integrity digests, and syntactically valid templates. Optional fields default
to empty, false, or the values noted above. The built-in seeds are the source
of their defaults; there is no separate implicit CLI behavior for custom
definitions.
