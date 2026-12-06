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
mkdir -p /home/codex/.codex /home/codex/.cache/codex/packages /home/codex/.cache/codex/tmp /home/codex/.codex/app-server-daemon

# Remove stale empty SKILL.md stubs left by the kubelet when a skill's
# subPath mount is removed (issue #733). AgentHive skill files come from
# ConfigMaps and are never empty; user-written skills are not empty either.
# The only empty SKILL.md files are leftover mount-point stubs on the PVC.
for _skill_dir in /home/codex/.agents/skills/*/; do
    [ -d "$_skill_dir" ] || continue
    _skill_md="$_skill_dir/SKILL.md"
    if [ -f "$_skill_md" ] && [ ! -s "$_skill_md" ]; then
        rm -f "$_skill_md"
    fi
done

# --- AGENTHIVE_CODEX_DAEMON_RESET_START ---
# Clear stale Codex daemon state from a restored saved config. The daemon
# binary lives in ~/.cache/codex/packages (not saved), while per-pod
# runtime state (daemon.lock, pid files, stale socket symlinks) lives in
# ~/.codex/app-server-daemon/ and ~/.codex/app-server-control/ (which IS
# saved). After a restore, Codex sees the old state, treats the daemon as
# "installed but broken", and refuses to reinstall it (#392). Nothing can
# be running at container start (/tmp is fresh), so clearing is always safe.
#
# Test harness: the Go test in internal/instances/codex_daemon_reset_test.go
# extracts this function between the markers and runs it against a temp dir.
_reset_codex_daemon_state() {
    _codex_home="${1:-/home/codex/.codex}"

    # Remove app-server-control entirely (dir, file, or symlink).
    _control="$_codex_home/app-server-control"
    if [ -e "$_control" ] || [ -L "$_control" ]; then
        rm -rf "$_control"
    fi

    # Remove everything in app-server-daemon except settings.json.
    _daemon="$_codex_home/app-server-daemon"
    if [ -d "$_daemon" ]; then
        for _f in "$_daemon"/* "$_daemon"/.[!.]* "$_daemon"/..?*; do
            [ -e "$_f" ] || [ -L "$_f" ] || continue
            _base="${_f##*/}"
            [ "$_base" = "settings.json" ] && continue
            rm -rf "$_f"
        done
    fi
}
_reset_codex_daemon_state
# --- AGENTHIVE_CODEX_DAEMON_RESET_END ---

if ! node -e 'const fs = require("fs"); const path = "/home/codex/.codex/app-server-daemon/settings.json"; let settings = {}; try { const parsed = JSON.parse(fs.readFileSync(path, "utf8")); if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) throw new Error("expected a JSON object"); settings = parsed; } catch (error) { if (error.code !== "ENOENT") console.error(`Ignoring invalid Codex daemon settings: ${error.message}`); } const updater = settings.updater && typeof settings.updater === "object" && !Array.isArray(settings.updater) ? settings.updater : {}; settings.updater = { ...updater, autoUpdateEnabled: false }; const temporary = `${path}.${process.pid}.tmp`; fs.writeFileSync(temporary, JSON.stringify(settings)); fs.renameSync(temporary, path);'; then
    printf '%s\n' 'Unable to disable Codex daemon updates; continuing startup.' >&2
fi

for path in /home/codex/.codex/packages /home/codex/.codex/.tmp; do
    if [ -L "$path" ] || [ -e "$path" ]; then
        if [ -d "$path" ] && [ ! -L "$path" ]; then
            rm -rf "$path"
        else
            rm -f "$path"
        fi
    fi
done
ln -s /home/codex/.cache/codex/packages /home/codex/.codex/packages
ln -s /home/codex/.cache/codex/tmp /home/codex/.codex/.tmp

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
    . /etc/agent-entrypoint/task-wait.sh
    exec codex exec --dangerously-bypass-approvals-and-sandbox -- "$AGENT_TASK_INSTRUCTIONS"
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
# Codex now runs on the normal screen (alternate_screen = "never" in the
# system config, issue #375), so tmux handles mouse and selection.
if [ -n "${TTYD_CREDENTIAL:-}" ]; then
    # Issue #557: advertise OSC 8 hyperlink support so tmux passes links through to ttyd.
    exec ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -a -c "$TTYD_CREDENTIAL" /etc/agent-entrypoint/agenthive-session
else
    # Issue #557: advertise OSC 8 hyperlink support so tmux passes links through to ttyd.
    exec ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -a /etc/agent-entrypoint/agenthive-session
fi
