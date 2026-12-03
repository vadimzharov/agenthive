#!/bin/sh
# Runs directly as UID 1000 (non-root). The /etc/passwd overlay (passwd-init
# init container) ensures `whoami`, SSH, and other tools resolve the correct
# user name and home directory. No root phase, no su-exec, no user
# creation -- the container starts as the agent user.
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

# Ensure XDG/config directories exist under the home emptyDir.
# These writes are all under /home/claude which is a writable emptyDir.
mkdir -p /home/claude/.claude /home/claude/.cache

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
}
_migrate_claude_sessions
# --- AGENTHIVE_SESSION_MIGRATION_END ---

# --- AGENTHIVE_CLAUDE_JSON_MIGRATION_START ---
# One-time migration of .claude.json into the config PVC (#51, #54).
# With CLAUDE_CONFIG_DIR=/home/claude/.claude set, Claude Code keeps
# .claude.json inside the PVC. An instance from before that fix may not
# have it there yet, so restore it once from the newest backup over 1 KB
# (smaller ones are post-restart stubs). The marker makes this run only
# once: a user who later deletes .claude.json on purpose (to reset
# onboarding or the account) must not get it silently restored. Skipped in
# task mode, where the config dir is an emptyDir.
_migrate_claude_json() {
    local config_dir="${1:-/home/claude/.claude}"
    local marker="$config_dir/.agenthive-claude-json-migrated"

    if [ ! -f "$marker" ]; then
        if [ ! -f "$config_dir/.claude.json" ]; then
            local best=""
            local best_suffix=""
            for f in "$config_dir"/backups/.claude.json.backup.*; do
                [ -f "$f" ] || continue
                local size
                size=$(wc -c < "$f")
                [ "$size" -gt 1024 ] || continue
                local suffix="${f##*.}"
                if [ -z "$best" ] || [ "$suffix" -gt "$best_suffix" ] 2>/dev/null; then
                    best="$f"
                    best_suffix="$suffix"
                fi
            done
            if [ -n "$best" ]; then
                cp "$best" "$config_dir/.claude.json"
            fi
        fi
        : > "$marker"
    fi
}

if [ -z "${AGENT_TASK_INSTRUCTIONS:-}" ]; then
    _migrate_claude_json "${CLAUDE_CONFIG_DIR:-/home/claude/.claude}"
fi
# --- AGENTHIVE_CLAUDE_JSON_MIGRATION_END ---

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
    . /etc/agent-entrypoint/task-wait.sh
    exec claude -p --dangerously-skip-permissions -- "$AGENT_TASK_INSTRUCTIONS"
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
    # Issue #557: advertise OSC 8 hyperlink support so tmux passes links through to ttyd.
    exec ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -c "$TTYD_CREDENTIAL" tmux start-server \; set -as terminal-features ',xterm*:hyperlinks' \; set -g history-limit 20000 \; set -g mouse on \; set -g set-clipboard on \; new-session -A -s agent claude --add-dir "${AGENTHIVE_UPLOADS_DIR}"
else
    # Issue #557: advertise OSC 8 hyperlink support so tmux passes links through to ttyd.
    exec ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true tmux start-server \; set -as terminal-features ',xterm*:hyperlinks' \; set -g history-limit 20000 \; set -g mouse on \; set -g set-clipboard on \; new-session -A -s agent claude --add-dir "${AGENTHIVE_UPLOADS_DIR}"
fi
