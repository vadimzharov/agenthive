# Agent environment variables

AgentHive sets environment variables in the main agent container to identify
the configured agent and connect it to its configuration, uploads, and
optional services. Some values are present only when the related feature is
enabled.

## Variables available to agent workflows

These names are part of the agent environment contract. Values marked
conditional appear only when the feature is enabled.

| Variable | Meaning | Availability |
|---|---|---|
| `AGENTHIVE_AGENT_NAME` | The exact name shown for the agent in AgentHive. | Persistent and task agents. |
| `AGENTHIVE_AGENT_TYPE` | The agent definition ID, including custom definition IDs. | Persistent and task agents. |
| `AGENTHIVE_UPLOADS_DIR` | Directory where uploaded files are stored for the selected agent type. | Persistent agents. |
| `AGENTHIVE_URL` | AgentHive URL used by integrations. | When AgentHive access is enabled. |
| `AGENTHIVE_INSTANCE_ID` | Stable ID for the current agent, used with AgentHive access. | When AgentHive access is enabled. |
| `AGENTHIVE_DOCS_URL` | URL of the documentation site served by this AgentHive instance. | When the AgentHive docs capability is enabled. |
| `AGENTHIVE_CA_FILE` | Path to AgentHive's CA certificate for HTTPS clients. During a [CA rotation](../reference/security.md#in-cluster-https) the file holds both the old and new CA and is updated in place. A client that reads the file only once at startup will fail when the new serving certificate is switched in; restart it or have it reload the file for each connection. | When the internal CA is enabled. |
| `AGENTHIVE_SHARE_DIR` | Directory shared with the web-share capability. | When web-share is enabled. |
| `AGENTHIVE_SHARE_URL` | URL for the web-share capability. | When web-share is enabled. |

The identity values are added to new task runs automatically. Existing
persistent agents receive them after an administrator applies **Update** and
the agent pod restarts.

## Other environment variables managed by AgentHive

These remaining values support the container, task runner, and optional
capabilities. They are implementation details and may change between
releases.

| Variable | Purpose |
|---|---|
| `HOME`, `PATH`, `TZ` | Set the agent's home directory, executable search path and time zone. `PATH` includes `/opt/agenthive/cli` so the `ah` CLI is available without a full path. |
| `AGENT_WORKDIR` | Names the agent's working directory. |
| `AGENTHIVE_PATH` | Contains the agent's configured `PATH`, which `/etc/profile.d/agenthive-path.sh` restores for login shells. |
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
| `GIT_EXEC_PATH`, `C_INCLUDE_PATH`, `CPLUS_INCLUDE_PATH`, `LIBRARY_PATH`, `LD_LIBRARY_PATH`, `ICU_DATA` | Point development tools at toolbox-provided executables and libraries when the toolbox is enabled. |
| `GOPATH`, `GOMODCACHE`, `GOCACHE`, `NPM_CONFIG_CACHE` | Keep the Go and npm caches on the data volume, so they survive a restart. You can set them yourself, as a variable or in an environment credential: your value replaces AgentHive's. |

For gateway access, attach an environment credential named `LLM_API_KEY`
for opencode or Codex CLI, or `ANTHROPIC_API_KEY` for Claude Code. AgentHive
passes these credential values to the agent container; they are not defaults
and are not shown again in the UI. See [LLM gateway credential names](agent-options.md#llm-gateway-credential-names).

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
cannot use those names either. Agent definitions and capabilities cannot set
these platform-managed names: `AGENTHIVE_AGENT_NAME`,
`AGENTHIVE_AGENT_TYPE`, `AGENTHIVE_UPLOADS_DIR`, `AGENTHIVE_URL`,
`AGENTHIVE_INSTANCE_ID`, `AGENTHIVE_DOCS_URL`,
`AGENTHIVE_CA_FILE`, `AGENTHIVE_PATH`, `AGENTHIVE_BUILDKIT_ENABLED`, and
`AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS`.

Gateway credential names are user-supplied values, not reserved names.
