# Hermes Agent example

This page shows a complete, working [agent definition](create-your-own-agent.md)
for [Hermes Agent](https://github.com/NousResearch/hermes-agent) by Nous Research.
It demonstrates how to add a custom agent that is not built in to AgentHive,
following only the [Create your own agent](create-your-own-agent.md) guide.

## Full definition

```yaml
apiVersion: agenthive.io/v1alpha1
kind: AgentDefinition
metadata:
  name: hermes
spec:
  displayName: Hermes Agent
  hiveLabel: HM
  summary: Hermes Agent by Nous Research — a versatile coding agent.
  install:
    image: "nousresearch/hermes-agent:v1.0.2@sha256:08cb9e4a747055943ab6e7d9c3940c1a622cd032e7bf2f0c63cf9afcb080158a"
  user: {name: hermes, home: /opt/data}
  paths:
    config: /opt/data/.hermes
    data: /opt/data/.cache
    uploads: /opt/data/.cache/agenthive-uploads
  saveConfig:
    enabled: true
    excludes: ["./logs", "./backups", "./state-snapshots", "./.env", "./cache"]
  env:
    - {name: HERMES_HOME, value: /opt/data/.hermes/home}
    - {name: PYTHONUNBUFFERED, value: "1"}
  llm:
    keyEnv: OPENAI_API_KEY
    env:
      - {name: OPENAI_BASE_URL, value: "{{ .llm.baseUrl }}"}
      - {name: HERMES_INFERENCE_MODEL, value: "{{ .llm.defaultModel }}", omitEmpty: true}
  setup: |
    # Hermes is installed at /opt/hermes. The agent-entrypoint sets PATH
    # without /opt/hermes/bin or /opt/hermes/.venv/bin, so prepend them.
    # System utilities must come before agent-tools (Alpine binaries on
    # a Debian image) so readlink etc. use glibc.
    export PATH=/opt/hermes/bin:/opt/hermes/.venv/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:${PATH}

    # Create HERMES_HOME as a subdirectory under the config mount so it
    # is owned by the agent user (the mount root is root-owned).
    mkdir -p "$HERMES_HOME"

    # Seed config.yaml if missing (Hermes reads this for model/provider settings).
    # The setup script is a raw shell script — Go templates are not
    # processed here. Use shell variables set by llm.env instead.
    # Hermes custom provider uses model.base_url + model.api_key with
    # "${VAR}" syntax to reference env vars.
    if [ ! -f "$HERMES_HOME/config.yaml" ]; then
      cat > "$HERMES_HOME/config.yaml" <<YAML
    model:
      default: "${HERMES_INFERENCE_MODEL}"
      provider: custom
      base_url: "${OPENAI_BASE_URL}"
      api_key: "\${YOUR_API_KEY_ENV_VAR}"
    YAML
    fi
  interactive:
    terminal:
      command: [hermes]
  task:
    command: [sh, -c, 'hermes -z "$AGENT_TASK_INSTRUCTIONS" --yolo']
    output: text
  resources:
    requests: {cpu: 500m, memory: 1Gi}
    limits: {memory: 4Gi}
  modes: [persistent, task]
```

Replace `YOUR_API_KEY_ENV_VAR` with the environment variable that holds your
LLM provider's API key (for example `LITELLM_API_KEY` if you use a LiteLLM
proxy, or `OPENAI_API_KEY` for direct OpenAI access). Attach an env credential
that provides that variable. AgentHive renders `{{ .llm.baseUrl }}` and
`{{ .llm.defaultModel }}` from the agent's LLM gateway settings at creation
time — the `setup` script uses the resulting shell variables.

## Why each non-obvious field is set

**`install.image`** — The official `nousresearch/hermes-agent` image,
pinned to v1.0.2 by digest. Hermes is a Python application; there is no
npm install step. The image is approximately 1.2 GB (amd64) because it
bundles Playwright browsers, ffmpeg, Node, and a full Python venv.

**`user.name: hermes`, `user.home: /opt/data`** — The image's runtime
user is `hermes` with home `/opt/data`, which is the persistent home
volume.

**`HERMES_HOME` env var** — Points Hermes to a subdirectory under the
persistent config mount. The subdirectory is created by the `setup`
script as the agent user, so Hermes (which checks directory ownership)
accepts it. See the "Config directory ownership" note below.

**`llm` block** — Hermes uses a "custom" provider for any
OpenAI-compatible endpoint. `keyEnv` documents which env var the gateway
key maps to. The `env` entries set `OPENAI_BASE_URL` and
`HERMES_INFERENCE_MODEL` so the `setup` script can write them into
`config.yaml` (the setup script is raw shell, not a Go template, so it
uses shell variables rather than `{{ }}` syntax).

**`setup` script** — Does three things:
1. Prepends `/opt/hermes/bin` and `/opt/hermes/.venv/bin` to `PATH`.
   AgentHive's entrypoint sets a `PATH` that does not include these
   directories, so `hermes` would not be found without this.
2. Creates `HERMES_HOME` as a user-owned subdirectory under the config
   mount.
3. Seeds `config.yaml` with the custom provider configuration using
   shell variables. The `"${VAR}"` syntax is Hermes's own env-var
   reference format (documented in its providers reference).

**`task.command`** — Uses `hermes -z` (oneshot mode) with `--yolo` to
skip approval prompts. The `sh -c` wrapper is needed because Hermes's
`-z` flag takes the prompt as its own argument, not after `--`.
AgentHive appends `-- "$AGENT_TASK_INSTRUCTIONS"` to the command, so
the wrapper reads the instructions from the environment variable instead.

**`saveConfig.excludes`** — Hermes stores API keys in
`$HERMES_HOME/.env`, excluded by `./.env` in the excludes list. Logs,
backups, state snapshots, and caches are also excluded to keep saved
configs small and free of transient data.

## Known limits

**No toolbox compatibility.** The agent-tools toolbox is based on
Alpine Linux (musl libc), while the Hermes image is Debian-based
(glibc). The toolbox binaries cannot execute on the Hermes image,
and the Hermes launcher script (`/opt/hermes/bin/hermes`) uses
`readlink` from the toolbox PATH, which fails. **Do not enable the
`toolbox` capability** for Hermes agents. The `setup` script works
around the PATH issue by prepending system paths, but the toolbox
itself remains unusable.

**No TUI mode.** Hermes's TUI (`hermes --tui`) requires the Hermes
gateway service running in the background, which AgentHive does not
start (AgentHive replaces the image's s6-overlay entrypoint with its
own generic entrypoint). The classic terminal mode (`hermes` without
flags) works correctly.

**No task sessions.** Hermes's oneshot mode (`-z`) does not produce a
stable session ID that can be captured for task continuation. The
definition does not configure `task.session`, so persistent task
sessions are not available.

**Image size.** At ~1.2 GB, the first pull is slow on clusters with
limited bandwidth. Subsequent pulls use the layer cache.

## How to check it works

1. **Add the definition** on the Harness page's **Agents** tab. Paste
   the YAML, choose **Validate**, then **Save**.
2. **Create a persistent agent** with the **Terminal** capability
   (not Toolbox). Attach an env credential with your API key variable
   and set the LLM gateway URL.
3. **Open the terminal** and verify Hermes starts:
   ```
   $ hermes --version
   Hermes Agent v1.0.2 (...)
   ```
4. **Send a query** in the terminal:
   ```
   $ hermes -z "What is 2+2?" --yolo
   ```
   The agent should respond with the answer.
5. **Create a task agent** with a simple instruction and check that
   the task completes with status Succeeded.
