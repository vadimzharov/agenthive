#!/bin/sh
# Generic agent entrypoint (#639), the same for every agent definition.
# Runs directly as UID 1000; the passwd-init init container's /etc/passwd
# overlay resolves the user name and home.
#   1. agent-specific startup steps: setup.sh, from the definition's `setup`
#      (sourced, so its exports -- e.g. OPENCODE_TUI_CONFIG -- reach the agent);
#   2. task mode: wait for capabilities, run the definition's task command once;
#   3. "terminal" agents: ttyd + tmux (agenthive-session) is the pod's UI;
#      "web" agents: optional ttyd terminal in the background, then the
#      agent's own web server.
# The commands come from agent-commands.sh, rendered per release from the
# definition (args quoted by shArg; $VARs expand here at runtime).
set -eu

# Without a UTF-8 locale tmux marks every client utf8=0 and draws "_"
# instead of box-drawing characters (see agenthive-session).
export LANG=C.UTF-8
export LC_ALL=C.UTF-8

. /etc/agent-entrypoint/agent-files.sh
agenthive_copy_files

. /etc/agent-entrypoint/setup.sh

# Mounted repos trip git's dubious-ownership check. Guarded: with the
# toolbox off (issue #102) the minimal runtime has no git, and `set -e`
# would end the container here.
if command -v git >/dev/null 2>&1; then
    git config --global --get-all safe.directory 2>/dev/null | grep -qxF '*' || git config --global --add safe.directory '*'
fi

# Start in the workspace, not / (issue #46): vendor images have no WORKDIR.
# AGENT_WORKDIR is a single repo's clone subdirectory, else /workspace.
cd "${AGENT_WORKDIR:-/workspace}" 2>/dev/null || cd /workspace 2>/dev/null || true

. /etc/agent-entrypoint/agent-commands.sh

# Task mode (templates/task-job.yaml): this env var IS the mode switch.
if [ -n "${AGENT_TASK_INSTRUCTIONS:-}" ]; then
    . /etc/agent-entrypoint/task-wait.sh
    agent_task
fi

# ttyd + tmux rather than a bare shell: ttyd spawns a process per browser
# connection, and agenthive-session's `new-session -A` makes every viewer
# share one real agent session. Flags: issues #60, #83 (clipboard/mouse),
# #557 (OSC 8 hyperlinks via agenthive-session's tmux options).
if [ "$agent_kind" = web ]; then
    ttyd_pid=""
    if [ "${OPENCODE_ENABLE_TERMINAL:-false}" = "true" ]; then
        if [ -n "${TTYD_CREDENTIAL:-}" ]; then
            ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -a -p 7681 -c "$TTYD_CREDENTIAL" /etc/agent-entrypoint/agenthive-session &
        else
            ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -a -p 7681 /etc/agent-entrypoint/agenthive-session &
        fi
        ttyd_pid=$!
    fi
    # Supervisor loop (#1018): runs agent_interactive_child in the
    # background, so the shell stays alive to restart the process on
    # SIGHUP. PID file lets the API detect the new entrypoint and send
    # the signal. TERM/INT forward to the child (and ttyd) then exit.
    . /etc/agent-entrypoint/agent-supervisor.sh
    agent_supervise
fi
if [ -n "${TTYD_CREDENTIAL:-}" ]; then
    exec ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -a -c "$TTYD_CREDENTIAL" /etc/agent-entrypoint/agenthive-session
else
    exec ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -a /etc/agent-entrypoint/agenthive-session
fi
