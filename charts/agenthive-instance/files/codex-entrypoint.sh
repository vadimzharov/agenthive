#!/bin/sh
# Same shape as claude-entrypoint.sh (see its own comment) -- Codex CLI has
# no vendor image either, so this also runs on plain node:22-alpine, with
# the CLI itself, tmux, and ttyd all coming from the agent-runtime image
# (see agents/agent-runtime/Dockerfile), never from the optional toolbox.
set -eu

# No LANG/LC_ALL is set anywhere in this image, so tmux's own UTF-8
# detection (setlocale(LC_CTYPE, "") + nl_langinfo(CODESET) at attach
# time) sees the "C" locale and marks every client utf8=0 -- confirmed
# live via `tmux list-clients -F '#{client_utf8}'` -- and silently
# substitutes multi-byte box-drawing/block characters with ASCII "_"
# placeholders for those clients. See opencode-entrypoint.sh's own
# comment on this flag for the full story: this isn't a ttyd/xterm.js
# rendering bug, every renderer was correctly drawing the underscores
# it genuinely received.
export LANG=C.UTF-8
export LC_ALL=C.UTF-8

if [ "$(id -u)" = "0" ]; then
    PUID="${PUID:-1000}"
    PGID="${PGID:-1000}"

    # Same node:22-alpine uid/gid-1000 collision claude-entrypoint.sh
    # already works around -- see its own comment.
    deluser node 2>/dev/null || true
    delgroup node 2>/dev/null || true

    getent group codex >/dev/null 2>&1 || addgroup -g "$PGID" codex
    id codex >/dev/null 2>&1 || adduser -D -u "$PUID" -G codex -h /home/codex -s /bin/sh codex

    # $CODEX_HOME (config.toml, auth.json, session state) -- see
    # values.yaml's codexConfig comment for what lands here.
    for d in /home/codex/.codex /home/codex/.cache; do
        mkdir -p "$d"
        chown -R codex:codex "$d" 2>/dev/null || true
    done

    # Fix ownership of the agents-skills subPath directory on the config PVC.
    # kubelet creates the subPath target directory as root:root, so the
    # codex user can't write user skills there without this (issue #179).
    chown -R codex:codex /home/codex/.codex/agents-skills 2>/dev/null || true

    if [ -d /etc/codex-secrets/ssh ]; then
        mkdir -p /home/codex/.ssh
        cp -rL /etc/codex-secrets/ssh/. /home/codex/.ssh/
        chown -R codex:codex /home/codex/.ssh
        chmod 700 /home/codex/.ssh
        find /home/codex/.ssh -type f -exec chmod 600 {} \;
    fi
    chown codex:codex /home/codex 2>/dev/null || true

    exec su-exec codex "$0" "$@"
fi

# Guarded: with the toolbox off (issue #102) the minimal agent-runtime
# image has no git at all, and `set -e` would end the container here.
if command -v git >/dev/null 2>&1; then
    git config --global --get-all safe.directory 2>/dev/null | grep -qxF '*' || git config --global --add safe.directory '*'
fi

# Start in the workspace, not / (issue #46): the vendor node:22-alpine
# image has no WORKDIR, so without this tmux -- and the agent inside it --
# inherits cwd / and never sees the cloned repo. AGENT_WORKDIR comes from
# the chart (agenthive-instance.agentWorkdir: a single repo's clone
# subdirectory, else /workspace); fall back to /workspace if it's unset or
# doesn't exist (e.g. a clone that was later deleted by hand).
cd "${AGENT_WORKDIR:-/workspace}" 2>/dev/null || cd /workspace 2>/dev/null || true

# Task mode (see templates/task-job.yaml): same presence-check idiom as
# opencode-entrypoint.sh/claude-entrypoint.sh's own task-mode branches.
# --dangerously-bypass-approvals-and-sandbox: no human in this pod to
# approve anything, same reasoning --auto/--dangerously-skip-permissions
# get in the other two agents' own task-mode invocations -- Codex's own
# docs describe this flag as intended for exactly this kind of isolated,
# unattended environment.
if [ -n "${AGENT_TASK_INSTRUCTIONS:-}" ]; then
    exec codex exec "$AGENT_TASK_INSTRUCTIONS" --dangerously-bypass-approvals-and-sandbox
fi

# tmux, not a bare shell -- same reasoning as claude-entrypoint.sh's own
# tail: a fresh ttyd-spawned process per browser connection would fork a
# new Codex session on every reconnect/second tab instead of sharing one.
# -t rendererType=dom: not load-bearing for the actual bug -- see
# opencode-entrypoint.sh's own comment on this flag and on the LANG/
# LC_ALL export above it.
# Clipboard and mouse flags (macOptionClickForcesSelection, set-clipboard
# on, mouse on, history-limit): see opencode-entrypoint.sh's own comment on
# them (issues #60, #83). `mouse on` is what makes the wheel scroll here:
# this agent prints to the normal screen and never asks for the mouse.
if [ -n "${TTYD_CREDENTIAL:-}" ]; then
    exec ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -c "$TTYD_CREDENTIAL" tmux start-server \; set -g history-limit 20000 \; set -g mouse on \; set -g set-clipboard on \; new-session -A -s agent codex
else
    exec ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true tmux start-server \; set -g history-limit 20000 \; set -g mouse on \; set -g set-clipboard on \; new-session -A -s agent codex
fi
