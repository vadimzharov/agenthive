# Agent environment variables

AgentHive sets environment variables in agent containers to connect the
selected coding agent to its configuration, uploads, and optional services.
Some values are present only when the related feature is enabled.

## Variables managed by AgentHive

| Variable | Purpose |
|---|---|
| `HOME`, `PATH`, `TZ` | Set the agent's home directory, executable search path and time zone. |
| `AGENT_WORKDIR` | Names the agent's working directory. |
| `AGENTHIVE_PATH` | Copies the container's `PATH`, which `/etc/profile.d/agenthive-path.sh` restores for login shells. |
| `AGENTHIVE_UPLOADS_DIR` | Points to the directory where uploaded files are stored for the selected agent type. |
| `AGENTHIVE_CA_FILE` | Points to AgentHive's CA certificate when internal HTTPS is enabled. Tools that need to trust AgentHive can use this file. |
| `AGENTHIVE_BUILDKIT_ENABLED` | Tells task agents whether BuildKit is enabled; used while waiting for task dependencies. |
| `AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS` | Sets the task workload readiness wait limit. |
| `AGENT_TASK_INSTRUCTIONS` | Supplies the written instructions to a task agent. |
| `BUILDKIT_HOST`, `BUILDKIT_TLS_DIR` | Configure BuildKit access when the Docker build capability is enabled. TLS details are mounted only when configured. |
| `GIT_CONFIG_GLOBAL` | Points Git at a managed configuration file. Its location is on persistent config storage so Git settings can survive restarts. |
| `TERMINFO_DIRS` | Points terminal tools at the toolbox image's terminfo database when it is mounted. |
| `CLAUDE_CONFIG_DIR` | Points Claude Code at its configuration and login data on the agent's config storage. |
| `ANTHROPIC_BASE_URL`, `ANTHROPIC_MODEL` | Set the Claude gateway URL and optional model when gateway routing is enabled. |
| `BROWSER_CDP_URL` | Gives the agent a local connection address when the Browser capability is enabled. |
| `DOCKER_CONFIG` | Points Docker tools at the attached registry login configuration when configured. |
| `GIT_EXEC_PATH`, `C_INCLUDE_PATH`, `CPLUS_INCLUDE_PATH`, `LIBRARY_PATH`, `LD_LIBRARY_PATH`, `ICU_DATA`, `GOPATH`, `GOMODCACHE`, `GOCACHE`, `NPM_CONFIG_CACHE` | Point development tools at toolbox-provided executables, libraries or caches when the toolbox is enabled. |

For gateway access, attach an environment credential named `LLM_API_KEY`
for opencode or Codex CLI, or `ANTHROPIC_API_KEY` for Claude Code. AgentHive
passes these credential values to the agent container; they are not defaults
and are not shown again in the UI. See [LLM gateway credential names](../use/create-edit-agent.md#llm-gateway-credential-names).

## File credentials

A file credential is mounted read-only under `/etc/agenthive/files/`. If the
credential has an environment variable name, AgentHive sets that variable to
the mounted file's path. For example, set the name to `KUBECONFIG` when a
tool should read a supplied kubeconfig. With the Kubernetes sandbox capability
enabled, tools use the sandbox service account unless a `KUBECONFIG` file
credential is attached.

## Reserved names

Custom environment variables and environment credentials cannot use
`HOME`, `PATH`, `TZ`, `AGENT_WORKDIR`, `GIT_CONFIG_GLOBAL`,
`TERMINFO_DIRS`, or names beginning with `AGENTHIVE_`. A file credential
cannot use those names either. AgentHive also validates names contributed by
the selected agent type and enabled capabilities, so a variable managed by
one of those features cannot be overridden.

The variables above cover the common chart-managed settings; optional
capabilities and the selected agent type add others. The chart templates and
environment validation determine the complete reserved-name set for a
particular agent. Gateway credential names are user-supplied values, not
reserved names.
