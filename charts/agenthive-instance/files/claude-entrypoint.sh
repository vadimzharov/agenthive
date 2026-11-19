#!/bin/sh
# Same shape as opencode-entrypoint.sh (see its own comment for why there's
# no user-renumbering branch), running on top of the vendor node:22-alpine
# image instead of the old custom-built claude-agent image -- Claude Code
# itself, tmux, and ttyd all come from the agent-runtime image now (see
# agents/agent-runtime/Dockerfile), not this image or the optional toolbox.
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

    # node:22-alpine already ships a "node" user/group at uid/gid 1000 --
    # confirmed the hard way ("adduser: unknown group claude", because
    # addgroup had silently failed on the gid collision). The old
    # custom-built image handled this with a baked-in `deluser node`;
    # same fix here, unconditionally, just at entrypoint time instead of
    # build time.
    deluser node 2>/dev/null || true
    delgroup node 2>/dev/null || true

    # This same script also runs against the old custom-built
    # claude-agent image if someone points image.repository/tag at it
    # deliberately (see values.yaml's image comment) -- it already bakes
    # in a claude user/group at build time, persisting across restarts,
    # unlike node:22-alpine's fresh-every-boot filesystem. Guard on
    # existence rather than assuming either way -- see
    # opencode-entrypoint.sh's own comment for why (confirmed the hard
    # way there, against the opencode-container counterpart of this same
    # image split).
    getent group claude >/dev/null 2>&1 || addgroup -g "$PGID" claude
    id claude >/dev/null 2>&1 || adduser -D -u "$PUID" -G claude -h /home/claude -s /bin/sh claude

    for d in /home/claude/.claude /home/claude/.cache; do
        mkdir -p "$d"
    done

    # --- AGENTHIVE_SESSION_MIGRATION_START ---
    # Migrate Claude sessions from the previous AGENT_WORKDIR to the current one
    # when the working directory changes (issue #99). Claude Code scopes sessions
    # by cwd: ~/.claude/projects/<sanitized-cwd>/. When AGENT_WORKDIR changes
    # (e.g., upgrade from pre-v0.2.0 `/`, or a saved config restored into
    # an instance with a different repo layout), the new cwd's project folder is empty and /resume
    # shows nothing. This migration moves sessions to keep them visible.
    #
    # Test harness: the Go test in internal/instances/session_migration_test.go
    # extracts this function between the markers and runs it against a temp dir.
    _migrate_claude_sessions() {
        local projects_dir="${CLAUDE_CONFIG_DIR:-/home/claude/.claude}/projects"
        local last_workdir_file="${CLAUDE_CONFIG_DIR:-/home/claude/.claude}/.agenthive-last-workdir"
        local current_workdir="${AGENT_WORKDIR:-/workspace}"

        # Sanitize: replace all non-alphanumeric chars with -
        local current_slug
        current_slug=$(printf '%s' "$current_workdir" | tr -c 'a-zA-Z0-9' '-')

        # Skip if slug exceeds 200 chars (Claude Code hashes longer slugs upstream)
        if [ "${#current_slug}" -gt 200 ]; then
            echo "[agenthive-session-migration] slug exceeds 200 chars, skipping migration"
            printf '%s' "$current_workdir" > "$last_workdir_file"
            return 0
        fi

        local current_folder="$projects_dir/$current_slug"

        # Determine previous slug
        local prev_slug=""
        if [ -f "$last_workdir_file" ]; then
            prev_slug=$(printf '%s' "$(cat "$last_workdir_file")" | tr -c 'a-zA-Z0-9' '-')
        elif [ ! -f "$last_workdir_file" ]; then
            # First run after fix: previous workdir was "/" for pre-v0.2.0 instances
            prev_slug="-"
        fi

        # Only migrate if workdir actually changed
        if [ -n "$prev_slug" ] && [ "$prev_slug" != "$current_slug" ]; then
            local prev_folder="$projects_dir/$prev_slug"
            mkdir -p "$current_folder"

            if [ -d "$prev_folder" ]; then
                echo "[agenthive-session-migration] migrating sessions from $prev_slug to $current_slug"

                # Move transcript files (.jsonl) that don't already exist in target
                for f in "$prev_folder"/*.jsonl; do
                    [ -f "$f" ] || continue
                    local base
                    base=$(basename "$f")
                    if [ ! -f "$current_folder/$base" ]; then
                        mv "$f" "$current_folder/$base"
                        echo "[agenthive-session-migration] moved $base"
                    else
                        echo "[agenthive-session-migration] $base exists in both folders, keeping both"
                    fi
                done

                # Move session subdirectories (<id>/) with subagent transcripts
                for d in "$prev_folder"/*/; do
                    [ -d "$d" ] || continue
                    local dname
                    dname=$(basename "$d")
                    if [ ! -e "$current_folder/$dname" ]; then
                        mv "$d" "$current_folder/$dname"
                        echo "[agenthive-session-migration] moved dir $dname"
                    else
                        echo "[agenthive-session-migration] dir $dname exists in both folders, keeping both"
                    fi
                done

                # Move memory/ if target doesn't have one
                if [ -d "$prev_folder/memory" ] && [ ! -e "$current_folder/memory" ]; then
                    mv "$prev_folder/memory" "$current_folder/memory"
                    echo "[agenthive-session-migration] moved memory/"
                elif [ -d "$prev_folder/memory" ] && [ -e "$current_folder/memory" ]; then
                    echo "[agenthive-session-migration] memory/ exists in both folders, keeping both"
                fi
            fi
        fi

        # Record current workdir for next time
        printf '%s' "$current_workdir" > "$last_workdir_file"
        chown -R claude:claude "$last_workdir_file" 2>/dev/null || true
    }
    _migrate_claude_sessions
    # --- AGENTHIVE_SESSION_MIGRATION_END ---

    # Migrate .claude.json into the PVC so it survives pod restarts.
    # With CLAUDE_CONFIG_DIR=/home/claude/.claude set, Claude Code writes
    # .claude.json inside ~/.claude/ (the PVC mount) instead of the
    # ephemeral $HOME overlay. On first boot after the fix, the PVC may
    # not have .claude.json yet -- restore it from the overlay or from
    # the newest backup that is above the size threshold.
    if [ ! -f /home/claude/.claude/.claude.json ]; then
        if [ -f /home/claude/.claude.json ]; then
            cp /home/claude/.claude.json /home/claude/.claude/.claude.json
        else
            # Pick the newest backup (highest epoch-ms suffix) that is
            # larger than 1024 bytes, to skip tiny post-restart files.
            best=""
            for f in /home/claude/.claude/backups/.claude.json.backup.*; do
                [ -f "$f" ] || continue
                sz=$(wc -c < "$f")
                [ "$sz" -gt 1024 ] || continue
                suffix="${f##*.}"
                if [ -z "$best" ]; then
                    best="$f"
                    best_suffix="$suffix"
                elif [ "$suffix" -gt "$best_suffix" ] 2>/dev/null; then
                    best="$f"
                    best_suffix="$suffix"
                fi
            done
            if [ -n "$best" ]; then
                cp "$best" /home/claude/.claude/.claude.json
            fi
        fi
    fi

    for d in /home/claude/.claude /home/claude/.cache; do
        chown -R claude:claude "$d" 2>/dev/null || true
    done

    if [ -d /etc/claude-secrets/ssh ]; then
        mkdir -p /home/claude/.ssh
        cp -rL /etc/claude-secrets/ssh/. /home/claude/.ssh/
        chown -R claude:claude /home/claude/.ssh
        chmod 700 /home/claude/.ssh
        find /home/claude/.ssh -type f -exec chmod 600 {} \;
    fi
    chown claude:claude /home/claude 2>/dev/null || true

    exec su-exec claude "$0" "$@"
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

# Task mode (see templates/task-job.yaml): presence of this env var IS
# the mode switch, same idiom opencode-entrypoint.sh's own task-mode
# branch uses. Unlike that branch, this one is the ONLY path that ever
# invokes `claude` directly -- the persistent-mode path below never did
# (it always wraps claude in ttyd+tmux, with no args passthrough at all),
# so there's no existing direct-exec behavior this could disturb.
# --dangerously-skip-permissions: no human in this pod to approve
# anything, same reasoning --auto gets in opencode's own task-mode
# invocation -- Claude Code's own docs describe this flag as intended
# exactly for a sandbox like this one.
if [ -n "${AGENT_TASK_INSTRUCTIONS:-}" ]; then
    exec claude -p "$AGENT_TASK_INSTRUCTIONS" --dangerously-skip-permissions
fi

# tmux, not a bare shell: ttyd normally spawns a fresh process per browser
# connection, which would kill/fork the actual Claude Code session on
# every reconnect or second browser tab. `new-session -A` attaches to the
# existing "agent" session if one's already running, so every viewer
# shares the one real session for as long as this container's been up.
# -t rendererType=dom: not load-bearing for the actual bug -- see
# opencode-entrypoint.sh's own comment on this flag and on the LANG/
# LC_ALL export above it.
# Clipboard and mouse flags (macOptionClickForcesSelection, set-clipboard
# on, mouse on, history-limit): see opencode-entrypoint.sh's own comment on
# them (issues #60, #83). `mouse on` is what makes the wheel scroll here:
# this agent prints to the normal screen and never asks for the mouse.
if [ -n "${TTYD_CREDENTIAL:-}" ]; then
    exec ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -c "$TTYD_CREDENTIAL" tmux start-server \; set -g history-limit 20000 \; set -g mouse on \; set -g set-clipboard on \; new-session -A -s agent claude
else
    exec ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true tmux start-server \; set -g history-limit 20000 \; set -g mouse on \; set -g set-clipboard on \; new-session -A -s agent claude
fi
