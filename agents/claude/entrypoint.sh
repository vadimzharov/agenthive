#!/bin/sh
# Same root-then-chown-then-drop-privileges shape as opencode-docker's own
# entrypoint.sh (see ../../../opencode-docker/entrypoint.sh) -- new/
# rescheduled PVCs land root:root regardless of the image's own USER, so
# this still needs a root phase to fix that up before running as uid 1000.
set -eu

if [ "$(id -u)" = "0" ]; then
    PUID="${PUID:-1000}"
    PGID="${PGID:-1000}"

    [ "$(id -g claude)" = "$PGID" ] || groupmod -o -g "$PGID" claude 2>/dev/null || true
    [ "$(id -u claude)" = "$PUID" ] || usermod -o -u "$PUID" claude 2>/dev/null || true

    for d in /home/claude/.claude /home/claude/.cache; do
        mkdir -p "$d"
        chown -R claude:claude "$d" 2>/dev/null || true
    done

    if [ -d /etc/claude-secrets/ssh ]; then
        mkdir -p /home/claude/.ssh
        cp -rL /etc/claude-secrets/ssh/. /home/claude/.ssh/
        chown -R claude:claude /home/claude/.ssh
        chmod 700 /home/claude/.ssh
        find /home/claude/.ssh -type f -exec chmod 600 {} \;
    fi

    exec su-exec claude "$0" "$@"
fi

git config --global --add safe.directory '*'

# tmux, not a bare shell: ttyd normally spawns a fresh process per browser
# connection, which would kill/fork the actual Claude Code session on every
# reconnect or second browser tab. `new-session -A` attaches to the
# existing "agent" session if one's already running and only creates a
# fresh one the first time -- every viewer shares the one real session for
# as long as this container's been up. tmux's socket lives under /tmp,
# which is NOT one of the persisted PVCs, so a pod restart does still lose
# the live session (same as opencode's own TUI session would be lost on a
# restart) -- only cross-reconnect/multi-tab sharing within one container's
# lifetime is what this actually buys.
#
# TTYD_CREDENTIAL (see charts/opencode-instance/templates/secret.yaml),
# "user:pass" pre-formatted for ttyd's own -c flag -- empty/unset just
# means ttyd runs without its basic-auth prompt, same as today's default.
if [ -n "${TTYD_CREDENTIAL:-}" ]; then
    exec ttyd --writable -c "$TTYD_CREDENTIAL" tmux new-session -A -s agent claude
else
    exec ttyd --writable tmux new-session -A -s agent claude
fi
