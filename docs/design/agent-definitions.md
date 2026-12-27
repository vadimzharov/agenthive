# Design note: agent definitions

Issue: #635 (epic, v0.7.5). The format acceptance agent, pi (#636), shipped
in v0.7.7. This note follows the pattern of the capability catalog
([`capabilities.md`](capabilities.md)) on purpose: same kind of CRD, same
seeding, same admin-only editing, same "behind" detection.

## Contents

- [Goals](#goals)
- [Where things stand today](#where-things-stand-today)
- [Decisions](#decisions)
- [The format: `AgentDefinition`](#the-format-agentdefinition)
- [Adapters](#adapters)
- [Installing the CLI](#installing-the-cli)
- [The generic pod](#the-generic-pod)
- [Task mode](#task-mode)
- [The built-ins as definitions](#the-built-ins-as-definitions)
- [pi as a definition](#pi-as-a-definition)
- [Where definitions live](#where-definitions-live)
- [Instances, the API and the UI](#instances-the-api-and-the-ui)
- [Security model](#security-model)
- [Migration](#migration)
- [Phasing](#phasing)
- [Smaller decisions](#smaller-decisions)
- [Alternatives considered](#alternatives-considered)

## Goals

1. **An admin can run any coding-agent CLI without a code change.** A new
   agent is one `AgentDefinition` object: where the CLI comes from, how to
   start it, where it keeps its state, how to point it at the LLM gateway.
2. **The three built-ins use the same mechanism.** opencode, Claude Code
   and Codex become seeded definitions. One chart branch, one startup
   script, one task runner.
3. **Pinned, separately versioned agent CLIs.** Changing Claude Code's
   version doesn't need a new agent-runtime image and doesn't change Codex
   (the versioning half of #250).
4. **No silent changes to running agents.** A changed definition marks
   agents "behind" (#292), like a changed capability.

Non-goals: a marketplace of definitions; letting owners (non-admins)
define agents; running agents that need privileges beyond today's
restricted pod (see [Security model](#security-model)).

## Where things stand today

The `AgentDefinition` CRD seeds complete definitions for opencode, Claude
Code, and Codex. The signed-in catalog returns only valid definitions and
omits templates, setup scripts, and file contents. The chart now renders a
single generic agent container and entrypoint from definition fields,
including `setup`, `interactive`, `task`, paths, environment, resources and
overlay files. The entrypoint calls the generated `agent-commands.sh`.
Create preflight and create/update reject a missing or invalid definition
with its name and validation reason. Invalid definitions are not included in
the catalog. Several Go behavior branches and the opencode adapter migration
are still being completed in #639; task execution remains in `taskrunner.go`
for #641.

An agent type is hardcoded in four layers:

- **Go.** `AgentType` constants and the `agentProfiles` registry in
  `internal/instances/agents.go` (default image, config home, config
  owner, save excludes, `TerminalAlwaysOn`). On top of that, `switch` or
  `if` on the type across the runtime and UI: `taskrunner.go` (task CLI, session
  IDs, opencode's awk output projector), `secrets.go` and
  `provisioner.go` (which Service has the terminal), `upload.go` (uploads
  folder), `identity.go` (`ui` vs `tty` host suffix),
  `capabilities_normalize.go`/`capabilities_api.go` (terminal built in
  for Claude/Codex, opencode-only terminal), `hostconflict.go`. Codex
  skills mount as individual files; Claude and opencode use a folder mount
  (#741).
- **LLM gateway wiring**, three mechanisms: a generated `opencode.json`
  merged with the admin's own JSON (`opencode_config.go`, #128), a
  generated Codex `config.toml` (`codex_config.go`), and
  `ANTHROPIC_BASE_URL`/`ANTHROPIC_MODEL` env vars for Claude in the chart.
  The gateway key is `ANTHROPIC_API_KEY` for Claude and `LLM_API_KEY` for
  the others.
- **Chart.** The StatefulSet and task Job use one agent container driven by
  definition fields. A generic entrypoint sources per-agent setup from
  `setup.sh` and dispatches commands through `agent-commands.sh`. The chart
  still has opencode-specific terminal Service/routes.
- **agent-runtime image.** Shared boot and terminal tools, mounted into
  every pod. The Claude Code and Codex CLIs moved to definition-managed,
  pinned npm installs in #640.
- **UI.** About 19 checks of `agentType === "claude"` and similar in
  `web/src` (terminal-only agents, opencode JSON editor, gateway key name,
  restore hints, Hive table).
- **API/CRD.** `agentType` is an enum `[opencode, claude, codex]` in the
  `AgentInstance` CRD and in the OpenAPI spec (6 places). Image and
  resource defaults per type live in the settings store
  (`/api/agent-defaults`).

## Decisions

Agreed with the maintainer on 2026-12-04.

| Question | Decision |
|---|---|
| Built-ins vs. new agents | **One format for all agents.** No core/extension tiers. A definition may name an **adapter**: Go code with a narrow, fixed interface for what a template can't do. Only opencode uses one. See [Adapters](#adapters). |
| How the CLI gets into the pod | **An image that contains it, or a pinned npm package** installed by an init container on top of a base image, cached per version on the data volume. The Claude Code and Codex CLIs leave the agent-runtime image. See [Installing the CLI](#installing-the-cli). |
| Where definitions live | **An `AgentDefinition` CRD** in AgentHive's namespace. Built-ins are seeded from YAML embedded in the binary, the same way as `AgentCapability`. |
| Who can add or edit | **Admins only.** Owners pick from the list in the Create dialog. |
| Phasing | **v0.7.5:** the format, the CRD, the built-ins as seeded definitions, the generic chart and startup script, the generic task runner, the UI driven by the list, the Harness editor. **v0.7.7:** pi (#636) as a seeded definition, the acceptance test for the format. |

## The format: `AgentDefinition`

A namespaced CRD in AgentHive's namespace. The object's name is the agent
type id that instances reference (`spec.agentType: pi`). Here it is with
every block, using Claude Code:

```yaml
apiVersion: agenthive.io/v1alpha1
kind: AgentDefinition
metadata:
  name: claude                    # the agent type id; DNS label, ≤ 20 chars
  namespace: agenthive
spec:
  # --- catalog metadata
  displayName: Claude Code
  hiveLabel: CC                   # ≤ 6 chars, shown on the Hive hex
  summary: Anthropic's terminal coding agent.
  description: |
    …markdown shown in the Create dialog and on the Harness page…
  icon: |                         # optional inline SVG (≤ 8 KiB, sanitized);
    <svg …>…</svg>                # omitted = a monogram from hiveLabel
  adapter: ""                     # see "Adapters"; empty for most agents

  # --- where the CLI comes from (exactly one of image / npm)
  install:
    npm:
      package: "@anthropic-ai/claude-code"
      version: "2.3.1"            # exact version, required (no ranges, no "latest")
      integrity: "sha512-…"       # optional: tarball integrity, verified
      ignoreScripts: false        # some CLIs need postinstall (native binaries)
      bin: claude                 # optional; defaults to the package's single bin
    baseImage: node:22-alpine     # the pod's main image; also runs the install
  # install:
  #   image: ghcr.io/anomalyco/opencode:2.6.7   # the CLI is already in it

  # --- the in-container user and paths
  user:
    name: claude                  # /etc/passwd entry written by passwd-init; uid stays 1000
    home: /home/claude
  paths:
    config: /home/claude/.claude  # the `config` volume; Save config tars this
    data: /home/claude/.cache     # the `data` volume (caches, uploads)
    uploads: /home/claude/.cache/agenthive-uploads
    skills: /home/claude/.claude/skills   # optional; unset = agent has no skills
    skillsMount: folder            # folder (default) or files (Codex)
  saveConfig:
    enabled: true                 # false = no Save config / restore for this agent
    excludes: ["./lost+found", "./backups"]

  # --- environment for the agent container (templated, see below)
  env:
    - { name: CLAUDE_CONFIG_DIR, value: /home/claude/.claude }
    - { name: GIT_CONFIG_GLOBAL, value: /home/claude/.claude/.gitconfig }

  # --- generated files (templated); mounted read-only or written at start
  files: []                       # see Codex below

  # --- the LLM gateway (all optional)
  llm:
    keyEnv: ANTHROPIC_API_KEY     # the env credential name the dialog asks for
    env:                          # added only when the instance has a gateway
      - { name: ANTHROPIC_BASE_URL, value: "{{ .llm.baseUrl }}" }
      - { name: ANTHROPIC_MODEL, value: "{{ .llm.defaultModel }}", omitEmpty: true }

  # --- startup
  setup: |                        # optional sh, run by the generic entrypoint
    # (Claude's session migration and .claude.json migration move here,
    #  unchanged, from today's claude-entrypoint.sh)
  interactive:
    terminal:                     # the CLI is a TUI, served by ttyd + tmux
      command: ["claude", "--add-dir", "$AGENTHIVE_UPLOADS_DIR"]
  # interactive:
  #   web:                        # the CLI serves its own web UI (opencode)
  #     command: ["opencode", "web", "--hostname", "0.0.0.0", "--port", "4096"]
  #     port: 4096
  #     passwordEnv: OPENCODE_SERVER_PASSWORD   # the instance password, for the agent's own auth
  #     terminal: { command: ["opencode"] }     # optional extra TTY (today's opencode terminal)

  # --- unattended runs (task agents and tasks on persistent agents)
  task:
    command: ["claude", "-p", "--dangerously-skip-permissions"]
    session:
      generate: uuid              # AgentHive makes the id and passes it in
      startArgs: ["--session-id", "{{ .sessionId }}"]
      resumeArgs: ["--resume", "{{ .sessionId }}"]
    output: text                  # text | adapter

  # --- defaults an admin can override per instance
  resources:
    requests: { cpu: 250m, memory: 512Mi }
    limits: { memory: 2Gi }
  modes: [persistent, task]
```

### Templating

`env[].value`, `llm.env[].value`, `files[].content` (unless `fromAdapter`),
`task.*Args` and `interactive.*.command` are Go templates with a fixed context and the same
small function set as capabilities (`quote`, `default`, `toJson`,
`toYaml`, `lower`, `upper`, `trunc`):

| Name | Value |
|---|---|
| `.instance.id`, `.instance.name`, `.instance.mode`, `.instance.timezone` | the agent |
| `.paths.*`, `.user.*` | this definition's own paths and user |
| `.llm.enabled`, `.llm.baseUrl`, `.llm.models`, `.llm.defaultModel` | the instance's gateway settings |
| `.llm.keyEnv` | the env var name the key arrives in |
| `.sessionId` | task templates only |

Secrets never go through templates. The gateway key reaches the container
as an env credential the owner attaches (named `llm.keyEnv`), exactly as
today; a config file refers to it by name (`env_key = "LLM_API_KEY"` for
Codex, `"apiKey": "${LLM_API_KEY}"` for pi).

### Files

```yaml
files:
  - path: /etc/codex/config.toml  # absolute, inside the agent container
    mode: overlay                 # overlay: read-only subPath mount of a ConfigMap
                                  # seed: copied at each start if missing or empty
                                  # replace: written at each start, always
    content: |                    # a template (see Templating); Codex has no adapter
      check_for_update_on_startup = false
      sandbox_mode = "danger-full-access"
      {{- if .llm.enabled }}
      model = {{ .llm.defaultModel | quote }}
      model_provider = "llm"
      {{- end }}
      ...
```

Each file has either `content` (a template) or `fromAdapter: true`, which
only a definition with an adapter may use (opencode's `opencode.json`,
returned verbatim from the stored seed by the opencode adapter). Its
gateway merge happens once at creation. The Codex seed's template reproduces
today's `buildCodexConfigTOML` byte for byte; a test renders both. Files
are delivered from the instance's `<release>-agent-files` ConfigMap. Each
ConfigMap key combines a sanitized basename with a short hash of the full
path, so files with similar names in different directories remain distinct.

`overlay` mounts the file read-only at its target path; a changed overlay
is picked up when the agent restarts. `seed` copies the file only when the
target does not exist, and `replace` copies it on every start. These modes
also work for files in paths the user edits, such as pi's
`~/.pi/agent/models.json`. A seed file preserves user edits across restarts
only when its target is on persistent storage (`paths.config`, `paths.data`,
or `/workspace`); elsewhere it behaves like replace. Seed and replace files
are staged read-only under `/etc/agenthive/agent-files` before definition
setup runs. Static and rendered file content is limited to 900 KiB total.

## Adapters

An adapter is Go code compiled into AgentHive and named by a definition
(`adapter: opencode`). It can't render the pod, add containers or touch
the chart. It can only replace the generic behaviour at fixed hook points:

```go
// internal/agents/adapter.go
type Adapter interface {
	// RenderFiles may replace the generic rendering of the definition's
	// files, e.g. to return the OpenCode seed stored on the instance.
	RenderFiles(def Definition, spec StoredSpec, generic []File) (files []File, err error)

	// TaskOutput returns the shell filter a task's stdout goes through
	// (text for the log, session id to $TASK_DIR/session.id), or "" for
	// plain text.
	TaskOutput(def Definition) string
}
```

The list of adapters is fixed in code; admins can't add one. At first
there's exactly one, `opencode`:

- **RenderFiles:** returns the stored `opencode.json` seed verbatim.
  The seed is merged from the owner's JSON and gateway values at create;
  later edits happen in the agent's TTY.
- **TaskOutput:** today's `openCodeProjectAwk` for
  `opencode run --format json`.

Any definition can name an existing adapter, so an admin can copy the
opencode definition as `opencode-nightly` with a different image and keep
`adapter: opencode`. An adapter is removed when the generic format can do
its job (for example if opencode gains a plain-text task output).

The Claude session migration and the Codex daemon-state reset are not
adapters: they're startup shell, so they move into those definitions'
`setup` scripts. Their Go tests (`session_migration_test.go`,
`codex_daemon_reset_test.go`) keep extracting the function between the
markers, now from the seed YAML.

## Installing the CLI

Exactly one of:

**`install.image`.** The image already contains the CLI (opencode's vendor
image, or an admin's own image). It's the agent container's image. Nothing
is installed at start.

**`install.npm` + `install.baseImage`.** An init container,
`agent-cli-install`, runs **in the base image** (so native addons match
the ABI the agent runs on, the reason agent-runtime builds them on
`node:22-alpine` today):

```sh
dir=$DATA/agent-cli/<package>@<version>
if [ ! -f "$dir/.complete" ]; then
  npm install -g --prefix "$dir.tmp" [--ignore-scripts] "<package>@<version>"
  # verify integrity when set
  mv "$dir.tmp" "$dir" && touch "$dir/.complete"
fi
```

- `$DATA` is the `data` volume, so a persistent agent downloads a version
  once and restarts are instant. Older versions are pruned after a
  successful install. A task agent has an emptyDir data volume and
  installs on each run (about 10–30 s for Claude Code or Codex).
- The generic entrypoint puts `$dir/bin` first on `PATH`.
- Runs as uid 1000, restricted, like every other init container.
- Needs npm registry access from the agent pod. A fleet setting **npm
  registry** (Harness page) sets `NPM_CONFIG_REGISTRY` for the install, for
  mirrors and air-gapped installs. If agent egress is restricted (#258),
  the registry has to be allowed.
- A failed install fails the pod with the npm error in the init container
  log, which the agent page already shows (`Init:Error`).

**Versions.** `version` is exact and required. Changing it in the
definition marks every agent using it "behind"; **Update** rolls them,
like any definition change. An owner can't pick a different version per
agent (see [Smaller decisions](#smaller-decisions)).

**agent-runtime** keeps tini, su-exec, tmux, ttyd, terminfo, ps and CA
certificates. Its old `claude-cli` and `codex-cli` folders are removed.
Definitions, recipes, or scripts that used those folders must install the
CLI through the definition, as the built-in definitions do.

## The generic pod

The chart gets **one** `agent` container in `statefulset.yaml` and in
`task-job.yaml`, filled from a new `agent:` values block that AgentHive
computes from the definition. The per-agent startup scripts become one
`files/agent-entrypoint.sh`:

```sh
export LANG=C.UTF-8 LC_ALL=C.UTF-8
mkdir -p "$AGENT_CONFIG_DIR" "$AGENT_DATA_DIR"
command -v git >/dev/null && git config --global … safe.directory '*'
cd "${AGENT_WORKDIR:-/workspace}" 2>/dev/null || cd /workspace
[ -f /etc/agent-entrypoint/setup.sh ] && . /etc/agent-entrypoint/setup.sh
if [ -n "${AGENT_TASK_INSTRUCTIONS:-}" ]; then           # task agent
  . /etc/agent-entrypoint/task-wait.sh
  exec "$@" -- "$AGENT_TASK_INSTRUCTIONS"                # task.command
fi
case "$AGENT_UI" in
  terminal) exec ttyd … tmux … new-session -A -s agent $AGENT_COMMAND ;;
  web)      [ "$AGENT_TERMINAL" = true ] && ttyd -p 7681 … $AGENT_TERMINAL_COMMAND &
            exec $AGENT_COMMAND ;;
esac
```

What the definition drives, and what stays as it is:

| From the definition | Today's per-agent code it replaces |
|---|---|
| image (`install.image` or `baseImage`) | `DefaultImageRepository/Tag`, `/api/agent-defaults` images |
| `user`, `paths` → `HOME`, mounts of `home`/`config`/`data`/skills, passwd-init | three copies of the mounts and env in each workload |
| `paths.uploads` | `uploadsDirectory()` |
| `interactive.terminal` vs `.web` → port 7681 or `web.port`, host suffix `tty` or `ui`, which Service has the terminal, whether the terminal capability is built in | `TerminalAlwaysOn`, `mainHostSuffix`, the terminal `switch` in `secrets.go`/`provisioner.go`, the opencode-only terminal checks |
| `env`, `llm.env`, `files` | the Claude env block and the generic agent-files ConfigMap |
| `saveConfig` | `ConfigHomePath`, `ConfigOwner`, `ConfigSaveExcludes` |
| `resources` | per-type resource defaults in the settings store |

Shared env (CA, toolbox `PATH`, buildkit, browser CDP, custom env, file
credentials, SSH, Docker config) stays in chart helpers, written once,
with paths taken from `user.home`. The post-renderer contract with
capabilities is unchanged: label `agenthive.io/role: agent`, container
`agent`.

Capability `compatibility.agentTypes` keeps naming agent type ids, now
definition names, or `"*"`. A capability with a skill is incompatible with
a definition that has no `paths.skills`.

## Task mode

The task runner (`taskrunner.go`) builds its script from `task`:

| Field | Claude Code | Codex | opencode | pi |
|---|---|---|---|---|
| `command` | `claude -p --dangerously-skip-permissions` | `codex exec --dangerously-bypass-approvals-and-sandbox` | `opencode run --auto --format json` | `pi -p` |
| `session.generate` | `uuid` | — | — | — |
| `session.fromOutput` (regex on the log) | — | `session id: ([0-9a-f-]+)` | via adapter | — |
| `session.startArgs` | `--session-id {{ .sessionId }}` | — | — | — |
| `session.resumeArgs` | `--resume {{ .sessionId }}` | `resume {{ .sessionId }}` (subcommand position) | `--session {{ .sessionId }}` | — |
| `output` | text | text | adapter | text |

A definition with no `session` block can't **Continue** a task; the UI
hides the button, the API returns 409. A session has exactly one capture
method: `generate: uuid`, `fromOutput` (a regex with one capture group), or
`fromAdapter: true` (only for an adapter with task-output support).
`startArgs` and `resumeArgs` use `{position: end | afterFirst, args: [...]}`;
the position defaults to `end`, while Codex uses `afterFirst`.

## The built-ins as definitions

| | opencode | Claude Code | Codex CLI |
|---|---|---|---|
| `adapter` | `opencode` | — | — |
| `install` | `image: ghcr.io/anomalyco/opencode:<pinned>` | `npm: @anthropic-ai/claude-code@<pinned>` on `node:22-alpine` | `npm: @openai/codex@<pinned>` on `node:22-alpine` |
| `interactive` | `serve` (4096, `OPENCODE_SERVER_PASSWORD`), optional terminal | `terminal` | `terminal` |
| `setup` | TUI keybinding file for the optional terminal | session + `.claude.json` migration | daemon-state reset, disable self-update, `packages` symlinks |
| `files` | `opencode.json` (seed, via adapter) | — | `/etc/codex/config.toml` (overlay, generated by the Codex adapter) |
| `llm.keyEnv` | `LLM_API_KEY` | `ANTHROPIC_API_KEY` | `LLM_API_KEY` |

The opencode instance field `opencodeConfigJson` stays as it is in v0.7.5:
the adapter reads it. Its interactive terminal uses a version-aware command:
`opencode attach http://127.0.0.1:4096` on v1 and
`opencode --server http://127.0.0.1:4096` on v2, matching the shared
session launcher. Codex skills
are discovered under `/home/codex/.agents/skills`; `CODEX_HOME` is not set
by the chart. Opencode's seed lists the cache and XDG variables set by the
chart, while Claude and Codex seed only their type-specific variables. A
generic "agent config text" field is a later change, if a second adapter
needs one.

opencode moves from `latest` to a pinned tag, so its version stops
changing silently on restarts (the opencode half of #250).

## pi as a definition

Pi ships as the fourth built-in definition. The 1.9.0 package pin and
integrity are in `internal/agentseeds/seeds/pi.yaml`; its Node 24 image
satisfies the package's Node 22.19+ requirement. The definition uses
`PI_CODING_AGENT_DIR` for `/home/pi/.pi/agent`, and Save config includes
that directory, including `auth.json` and session history. The terminal
supports pi's own `/login` flow.

With an AgentHive LLM gateway, the definition replaces
`/home/pi/.pi/agent/models.json` with a generated `llm` provider using the
OpenAI completions API and `${LLM_API_KEY}` reference. Without a gateway it
writes `{"providers":{}}`. The definition seeds `settings.json` once, so
pi's own settings and `/model` changes survive restarts. With a gateway,
the selected model becomes pi's default at creation; a later gateway
change does not rewrite that setting. `/login` providers do not need an
entry in AgentHive's generated `models.json`.

Task runs use `pi -p --approve` and plain text output. AgentHive generates
a UUID and passes it as `--session-id` for both the initial task and
Continue, so continuation uses the same pi session. `--approve` applies to
non-interactive tasks; interactive pi keeps its default project trust
prompt rather than automatically loading project `.pi/` configuration.

The definition passed seed validation and local rendering checks for both
gateway modes, including valid JSON and the literal credential reference.
The task runner's generated start and Continue argv are covered by unit
tests. The combined CLI session behavior is still subject to the live
round-B check on the test cluster; if pi does not resume the first print-mode
session, remove the session block and Continue support from the definition.

## Where definitions live

The same rules as `AgentCapability` (see
[`capabilities.md`](capabilities.md#where-definitions-live)):

- `AgentDefinition` objects in AgentHive's namespace; the CRD ships in
  `charts/agenthive/templates/crds/`.
- Built-ins (`opencode`, `claude`, `codex`, `pi`) are YAML embedded in the
  binary (`internal/agentseeds/seeds/`). Adding a built-in takes one YAML
  file; the binary embeds `seeds/*.yaml` and discovers the name from the
  filename. Put picker help in the optional `hint` field. On startup AgentHive
  creates missing ones, annotated with the seed's hash. Unedited ones update with
  AgentHive; edited ones keep the admin's version and Harness offers the
  newer built-in with a diff and **Reset to built-in**.
- Saving through the API validates the definition and dry-runs a render
  for a sample persistent and task instance. Objects applied with
  `kubectl` are validated by the controller; an invalid one gets
  `Valid=False`, isn't offered in the Create dialog, and its agents keep
  their last good render.
- Deleting a definition that agents use is blocked by a finalizer
  (`agenthive.io/in-use`); the API returns the list of agents.
- Export and import are `kubectl get -o yaml` / `kubectl apply`.

## Instances, the API and the UI

- **`AgentInstance.spec.agentType`** stays, as a plain string naming a
  definition. The CRD enum goes away; validation is against existing,
  valid definitions. Agents created before v0.7.5 already hold
  `opencode`/`claude`/`codex`, so nothing is migrated in the CRs.
- **Behind detection (#292).** The rendered agent records the
  definition's generation; a newer one shows **Update available**, and
  **Update** / **Update all** roll agents onto it.
- **Per-instance image override** (today's image fields in the Create
  dialog) stays for `install.image` definitions. For npm definitions the
  owner sees the pinned version, read-only.
- **API.**
  - `GET /api/agent-definitions`: every signed-in user (what the Create
    dialog needs: id, display name, icon, summary, interactive kind,
    `llm.keyEnv`, modes, Save config support, Continue support, valid).
  - `GET/PUT/DELETE /api/agent-definitions/{id}`, `POST
    /api/agent-definitions`, `POST /api/agent-definitions/validate`:
    admins.
  - `/api/agent-defaults`: kept for one release as a view computed from
    the definitions (`PUT` edits the definition's image or resources),
    then removed in a later breaking release.
  - The OpenAPI `agentType` enums become `type: string` with a
    description pointing at `/api/agent-definitions`.
- **UI.**
  - Create dialog: the agent picker lists definitions (icon, name,
    summary), hiding invalid ones.
  - The 19 hardcoded checks become fields: `interactive` kind (terminal
    only, web plus optional terminal), `llm.keyEnv` (the gateway key
    hint), `adapter === "opencode"` (the opencode.json editor), Save
    config support, Continue support.
  - Harness page: an **Agents** section listing definitions (built-in,
    edited, custom, valid), with a YAML editor, validate, diff against the
    built-in, **Reset to built-in**, and **New agent** from a template.
    No form editor in v0.7.5; the YAML editor with server-side validation
    is enough for admins.

## Security model

- **Who:** only admins create, edit or delete definitions. Owners pick
  from valid definitions.
- **What a definition controls:** the image, the commands, env, files,
  paths under the agent's home, and npm package. That's code that runs in
  the agent's pod, so it's the same trust as choosing an image today, and
  the Harness editor says so ("you're responsible for what this image and
  package run").
- **What it can't change:** the pod's security. `runAsUser: 1000`,
  `runAsNonRoot`, no privilege escalation, all capabilities dropped, PSA
  `restricted`, the agent's own namespace and NetworkPolicies, the volumes
  set, and how credentials reach the container. None of these are in the
  format. `paths` must sit under `user.home`; `files` may also write under
  `/etc/<name>/` (read-only overlays), nothing else.
- **Supply chain:** npm versions are exact; `integrity` is supported and
  recommended; seeded built-ins ship with it set. A mirror registry is a
  fleet setting.

## Migration

- Seeded definitions reproduce today's pods. The phase that switches the
  chart has a golden test: render each built-in in both modes before and
  after, and diff. Expected differences only: the new install init
  container, the single entrypoint, pinned versions, env order.
- Existing agents show **Restart pending** once (their pod spec changes)
  and keep their volumes. Claude and Codex agents download their CLI on
  the first start after the upgrade.
- `## Upgrade notes` for v0.7.5: agent pods need npm registry access (or
  the npm registry setting), each existing agent restarts once, opencode
  is now pinned, admins pick CLI versions per definition on the Harness
  page.

## Phasing

All in v0.7.5 except phase 6. Each phase is a sub-issue of #635 and a PR.

1. **#638: CRD, seeds, catalog API (read-only).** `AgentDefinition` CRD,
   seeding, validation, `GET /api/agent-definitions`. Go reads the
   profile from definitions instead of `agentProfiles`; the chart is
   unchanged. No visible change.
2. **#639: Generic pod.** The `agent:` values block, one chart branch, one
   entrypoint, `setup` scripts in the seeds, `files`, `llm.env`, the
   `opencode` adapter's `RenderFiles`. The golden diff test. Removes the
   per-agent startup scripts and ConfigMaps.
3. **#640: npm install.** The `agent-cli-install` init container, the cache, the
   npm registry setting; Claude Code and Codex seeds switch to npm; opencode
   pinned.
4. **#641: Generic task runner.** `task` block, sessions, the adapter's
   `TaskOutput`; removes the `switch` in `taskrunner.go`.
5. **#642: UI and editing.** Create dialog from the list, the 19 checks
   replaced, Harness **Agents** section with the YAML editor, admin write
   API, finalizer, behind detection, docs.
6. **v0.7.7, #636:** pi ships as a seeded definition. No Go or chart-specific
   runtime change was needed; the generic definition fields cover its image,
   files, gateway provider and task session contract.

Dependencies: 2 and 4 after 1; 3 after 2; 5 after 1, and its editor after
2–4.

## Smaller decisions

Proposed in the first draft and accepted by the maintainer on 2026-12-04.

1. **Per-agent CLI version:** no. The version is per definition; an admin
   who needs two versions makes two definitions.
2. **Task agents download the CLI on every run** (10–30 s): accepted. No
   fleet-wide CLI cache.
3. **Definition icons:** inline SVG, sanitized server-side; a monogram
   from `hiveLabel` when unset.
4. **`/api/agent-defaults`:** a view computed from the definitions for one
   release, removed in the next breaking release.
5. **pi's base image:** `node:24-alpine` in pi's own definition; the other
   npm definitions stay on `node:22-alpine`.

## Alternatives considered

- **Two tiers** (built-ins stay hardcoded, new agents are data). Rejected:
  two code paths forever, and changing a built-in's version still needs a
  release. Adapters keep the agent-specific Go to two hook functions.
- **Pure data, no adapters.** Rejected for now: the format would grow a
  JSON deep-merge with owned keys and a JSON event parser that only
  opencode needs.
- **Image only.** Rejected: running pi or any npm-distributed CLI would
  need someone to build and push an image first.
- **CLI copy-in images** (like the toolbox). Rejected: still one image per
  agent and version to build and publish.
- **Definitions in the settings store.** Rejected: no `kubectl`
  export/import, no `Valid` condition, a different model from
  capabilities.
