#!/bin/sh
# Runs as the vendor ghcr.io/anomalyco/opencode image's own (root)
# entrypoint, via the `command` override in templates/statefulset.yaml --
# that image has no `opencode` user at all, unlike the old custom-built
# wrapper image this replaces (see opencode-docker/entrypoint.sh, whose
# chown-then-drop-privileges shape this still follows). Every container
# start of the vendor image is a fresh filesystem layer, so the user never
# pre-exists there -- but this same script also runs against the old
# custom image if someone points image.repository/tag at it deliberately
# (see values.yaml's image comment), which DOES already bake in an
# opencode user at build time, persisting across restarts. Guard
# creation on existence (not just `|| true` on addgroup, which already
# tolerated the group but not `adduser` failing loudly) so this script
# works against either -- confirmed the hard way against a real instance
# still on the old image: `adduser` without this crashed with "user
# 'opencode' in use" on every single boot.
set -eu

if [ "$(id -u)" = "0" ]; then
    PUID="${PUID:-1000}"
    PGID="${PGID:-1000}"

    getent group opencode >/dev/null 2>&1 || addgroup -g "$PGID" opencode
    id opencode >/dev/null 2>&1 || adduser -D -u "$PUID" -G opencode -h /home/opencode -s /bin/sh opencode

    # Config/data/state are container-exclusive, so it's both safe and
    # necessary to claim them -- fresh k8s PVCs land root:root regardless.
    # `|| true`: a read-only mount nested inside one of these trees (the
    # skills ConfigMap, or opencode-config's single-file overlay) makes
    # chown fail on just that subtree; the rest should still get chowned.
    for d in "$XDG_CONFIG_HOME/opencode" "$XDG_DATA_HOME/opencode" "$XDG_STATE_HOME/opencode"; do
        mkdir -p "$d"
        chown -R opencode:opencode "$d" 2>/dev/null || true
    done

    # Optional SSH deploy key from a k8s Secret, staged read-only at
    # /etc/opencode-secrets/ssh rather than mounted directly at ~/.ssh --
    # the pod's fsGroup forces group-read bits onto Secret-volume files,
    # and ssh refuses a group-readable identity file. Copy it into a
    # real, writable ~/.ssh and fix permissions here instead, while still
    # root.
    if [ -d /etc/opencode-secrets/ssh ]; then
        mkdir -p /home/opencode/.ssh
        cp -rL /etc/opencode-secrets/ssh/. /home/opencode/.ssh/
        chown -R opencode:opencode /home/opencode/.ssh
        chmod 700 /home/opencode/.ssh
        find /home/opencode/.ssh -type f -exec chmod 600 {} \;
    fi
    chown opencode:opencode /home/opencode 2>/dev/null || true

    exec su-exec opencode "$0" "$@"
fi

# Mounted repos trip git's dubious-ownership check; opencode shells out to
# git under the hood so this needs to be set before it runs.
git config --global --add safe.directory '*'

# Optional second UI (see values.yaml's opencodeTerminal) -- ttyd+tmux
# running the bare `opencode` TUI (not `opencode web`), using the exact
# ttyd/tmux binaries the claude branch's own entrypoint already relies on
# for its only UI (see agents/agent-tools/Dockerfile). Backgrounded, not
# exec'd: the web server below stays this script's actual foreground
# process, so this chart's readiness/liveness probes (which only ever
# check the web port) keep meaning what they've always meant. tini (PID 1,
# see statefulset.yaml's `command`) reaps this like any other orphaned
# child once this shell execs into opencode below.
# -t rendererType=canvas: ttyd's xterm.js client defaults to the WebGL
# renderer, which has a known glyph/texture-atlas bug that renders
# box-drawing/block characters (used by e.g. opencode's own splash logo
# and progress bars) as garbled/tofu boxes instead of solid blocks on
# some GPU/driver combinations. The canvas renderer doesn't hit this.
if [ "${OPENCODE_ENABLE_TERMINAL:-false}" = "true" ]; then
    if [ -n "${TTYD_CREDENTIAL:-}" ]; then
        ttyd --writable -t rendererType=canvas -p 7681 -c "$TTYD_CREDENTIAL" tmux new-session -A -s agent opencode &
    else
        ttyd --writable -t rendererType=canvas -p 7681 tmux new-session -A -s agent opencode &
    fi
fi

# Task mode (see templates/task-job.yaml): presence of this env var IS
# the mode switch, same "data presence drives behavior" idiom
# buildOpencodeConfigJSON already uses for LiteLLM activation -- not a
# separate flag to keep in sync. --auto: there's no human in this
# pod to approve anything, same reasoning --dangerously-skip-permissions
# gets in claude-entrypoint.sh's own task-mode branch. Returns (doesn't
# fall through to the persistent-mode exec below) so mode: persistent's
# behavior is completely untouched when this var is unset.
if [ -n "${AGENT_TASK_INSTRUCTIONS:-}" ]; then
    exec opencode run "$AGENT_TASK_INSTRUCTIONS" --auto
fi

exec opencode "$@"
