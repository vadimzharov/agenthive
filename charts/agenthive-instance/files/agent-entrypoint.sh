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

# Seed and replace files are staged from the read-only ConfigMap before the
# definition setup runs. The tab-separated manifest is rendered as data by
# the chart; paths and keys are never expanded into generated shell code.
while IFS="$(printf '\t')" read -r key dest mode; do
    [ -n "$key" ] || continue
    mkdir -p "$(dirname "$dest")" || { echo "agent file copy failed for $key at $dest" >&2; exit 1; }
    source="/etc/agenthive/agent-files/$key"
    if [ "$mode" = seed ] && [ -e "$dest" ]; then
        continue
    fi
    if [ "$mode" = replace ]; then
        tmp="${dest}.agenthive-tmp-$$"
        if ! cp "$source" "$tmp" || ! chmod 0644 "$tmp" || ! mv "$tmp" "$dest"; then
            rm -f "$tmp"
            echo "agent file copy failed for $key at $dest" >&2
            exit 1
        fi
    elif ! cp "$source" "$dest" || ! chmod 0644 "$dest"; then
        echo "agent file copy failed for $key at $dest" >&2
        exit 1
    fi
done < /etc/agent-entrypoint/agent-files.tsv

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
    if [ "${OPENCODE_ENABLE_TERMINAL:-false}" = "true" ]; then
        if [ -n "${TTYD_CREDENTIAL:-}" ]; then
            ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -a -p 7681 -c "$TTYD_CREDENTIAL" /etc/agent-entrypoint/agenthive-session &
        else
            ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -a -p 7681 /etc/agent-entrypoint/agenthive-session &
        fi
    fi
    agent_interactive
fi
if [ -n "${TTYD_CREDENTIAL:-}" ]; then
    exec ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -a -c "$TTYD_CREDENTIAL" /etc/agent-entrypoint/agenthive-session
else
    exec ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -a /etc/agent-entrypoint/agenthive-session
fi
