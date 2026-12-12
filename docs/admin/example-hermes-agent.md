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
    - {name: HERMES_HOME, value: /opt/data/.hermes}
    - {name: PYTHONUNBUFFERED, value: "1"}
  llm:
    keyEnv: LLM_API_KEY
    env:
      - {name: OPENAI_BASE_URL, value: "{{ .llm.baseUrl }}"}
      - {name: OPENAI_API_KEY, value: "{{ .llm.key }}"}
  setup: |
    # Hermes is installed at /opt/hermes. The agent-entrypoint sets PATH
    # without /opt/hermes/bin or /opt/hermes/.venv/bin, so prepend them.
    # System utilities must come before agent-tools (Alpine binaries on
    # a Debian image) so readlink etc. use glibc.
    export PATH=/opt/hermes/bin:/opt/hermes/.venv/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:${PATH}

    # Seed config.yaml if missing (Hermes reads this for model/provider settings).
    if [ ! -f "$HERMES_HOME/config.yaml" ]; then
      cat > "$HERMES_HOME/config.yaml" <<'YAML'
    model:
      default: "{{ .llm.defaultModel }}"
      provider: custom
      base_url: "{{ .llm.baseUrl }}"
    api_keys:
      custom:
        key_env: LLM_API_KEY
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

Replace `{{ .llm.baseUrl }}` and `{{ .llm.defaultModel }}` with your
actual gateway URL and model ID when using the definition through the
Harness page — AgentHive renders these templates from the agent's
LLM gateway settings at creation time.

## Why each non-obvious field is set

**`install.image`** — The official `nousresearch/hermes-agent` image,
pinned to v1.0.2 by digest. Hermes is a Python application; there is no
npm install step. The image is approximately 1.2 GB (amd64) because it
bundles Playwright browsers, ffmpeg, Node, and a full Python venv.

**`user.name: hermes`, `user.home: /opt/data`** — The image's runtime
user is `hermes` (UID 10000 in the image, remapped to UID 1000 by
AgentHive). The image's `HERMES_HOME` defaults to `/opt/data`, which is
the persistent home volume.

**`HERMES_HOME` env var** — Points Hermes to the persistent config
directory. Hermes stores config, sessions, and memory under this path.

**`llm` block** — Hermes uses a "custom" provider for any
OpenAI-compatible endpoint. `keyEnv` maps the gateway key to
`LLM_API_KEY`. The `env` entries set `OPENAI_BASE_URL` and
`OPENAI_API_KEY` so Hermes can reach the gateway. The `setup` script
also creates `config.yaml` with the provider and model settings.

**`setup` script** — Does two things:
1. Prepends `/opt/hermes/bin` and `/opt/hermes/.venv/bin` to `PATH`.
   AgentHive's entrypoint sets a PATH that does not include these
   directories, so `hermes` would not be found without this.
2. Seeds `~/.hermes/config.yaml` with the custom provider configuration.
   This file tells Hermes which LLM provider to use and which model to
   select.

**`task.command`** — Uses `hermes -z` (oneshot mode) with `--yolo` to
skip approval prompts. The `sh -c` wrapper is needed because Hermes's
`-z` flag takes the prompt as its own argument, not after `--`.
AgentHive appends `-- "$AGENT_TASK_INSTRUCTIONS"` to the command, so
the wrapper reads the instructions from the environment variable instead.

**`saveConfig.excludes`** — Hermes stores API keys in `~/.hermes/.env`,
which is excluded by `.env` in the excludes list. Logs, backups,
state snapshots, and the uv cache are also excluded to keep saved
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
   (not Toolbox). Attach an env credential with `LLM_API_KEY` and
   set the LLM gateway URL.
3. **Open the terminal** and verify Hermes starts:
   ```
   $ hermes --version
   Hermes Agent v1.0.2 (...)
   ```
4. **Send a query** in the terminal:
   ```
   $ hermes -q "What is 2+2?" --yolo
   ```
   The agent should respond with the answer.
5. **Create a task agent** with a simple instruction and check that
   the Tasks page shows the result.

## Guide gaps found

While following the [Create your own agent](create-your-own-agent.md)
guide to build this definition, the following gaps were identified:

1. **PATH not inherited from image.** The guide does not mention that
   AgentHive's entrypoint replaces the image's `PATH` environment
   variable. Images that install their CLI outside standard paths
   (like `/opt/hermes/bin`) need a `setup` script to prepend the
   correct directories to `PATH`.

2. **Config volume ownership.** The `config` volume is created as
   root-owned by Kubernetes. Agents that check config directory
   ownership (like Hermes) will fail unless the config directory is
   created by the agent user. The `setup` script approach works for
   creating files, but the directory itself remains root-owned. This
   is a current limitation for agents with strict ownership checks.

3. **Toolbox compatibility.** The guide does not warn that the
   Alpine-based toolbox is incompatible with Debian-based agent
   images. Users should be aware that not all agent images work with
   the `toolbox` capability.

4. **`files` vs `setup` for config seeding.** The `files` section
   creates files before the agent user runs, so files end up
   root-owned. For agents that check file ownership, use the `setup`
   script instead to create config files as the agent user.
