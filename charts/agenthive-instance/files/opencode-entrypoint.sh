#!/bin/sh
# Runs directly as UID 1000 (non-root). The /etc/passwd overlay (passwd-init
# init container) ensures `whoami`, SSH, and other tools resolve the correct
# user name and home directory. No root phase, no su-exec, no user
# creation -- the container starts as the agent user.
set -eu

# No LANG/LC_ALL is set anywhere in this image, so tmux's own UTF-8
# detection (setlocale(LC_CTYPE, "") + nl_langinfo(CODESET) at attach
# time) sees the "C" locale and marks every client utf8=0 -- confirmed
# live via `tmux list-clients -F '#{client_utf8}'`. tmux then silently
# substitutes multi-byte box-drawing/block characters (used by e.g.
# opencode's own splash logo) with ASCII "_" placeholders for those
# clients, which is what was actually reaching the browser -- not a
# rendering bug in ttyd/xterm.js at all, every renderer was correctly
# drawing underscores it genuinely received. Exporting this before ttyd
# spawns tmux fixes the client-side half of that detection.
export LANG=C.UTF-8
export LC_ALL=C.UTF-8

# Ensure XDG/config, XDG/data, and XDG/state directories exist. These are
# on PVCs mounted under /home/opencode and are group-writable from fsGroup:1000.
# The passwd-init init container pre-creates ~/.local/share, ~/.local/state
# and ~/.local/bin as UID 1000, so these mkdir calls succeed without the
# fallback.
mkdir -p "$XDG_CONFIG_HOME/opencode" "$XDG_DATA_HOME/opencode" "$XDG_STATE_HOME/opencode"

# Mounted repos trip git's dubious-ownership check; opencode shells out to
# git under the hood so this needs to be set before it runs.
# Guarded: with the toolbox off (issue #102) the minimal agent-runtime
# image has no git at all, and `set -e` would end the container here.
if command -v git >/dev/null 2>&1; then
    git config --global --get-all safe.directory 2>/dev/null | grep -qxF '*' || git config --global --add safe.directory '*'
fi

# Optional second UI (see values.yaml's opencodeTerminal) -- ttyd+tmux
# running the bare `opencode` TUI (not `opencode web`), using the exact
# ttyd/tmux binaries the claude branch's own entrypoint already relies on
# for its only UI (see agents/agent-tools/Dockerfile). Backgrounded, not
# exec'd: the web server below stays this script's actual foreground
# process, so this chart's readiness/liveness probes (which only ever
# check the web port) keep meaning what they've always meant. tini (PID 1,
# see statefulset.yaml's `command`) reaps this like any other orphaned
# child once this shell execs into opencode below.
# -t rendererType=dom: not load-bearing for the UTF-8/tmux substitution
# bug above (that was the actual cause of garbled box-drawing/block
# characters -- this flag was a dead end chased before finding it, left
# on dom since it's a perfectly reasonable renderer and there's no
# reason to churn it back to the webgl default).
#
# Clipboard (issue #60; the claude/codex entrypoints use the same flags):
# - macOptionClickForcesSelection=true: lets Option+drag force a terminal
#   (xterm.js) selection on macOS even while the app has mouse tracking
#   on, the Mac equivalent of Shift+drag. ttyd defaults it to false.
# - `set -g set-clipboard on`: tmux's default ("external") drops OSC 52
#   clipboard writes coming from the app inside it, which is how the
#   opencode TUI copies its own (plain-drag) selection. "on" forwards
#   them to ttyd's xterm.js, where AgentHive's terminal page handles
#   OSC 52 (web/src/lib/terminalClipboard.js).
# - `set -g mouse on` (issue #83): with tmux's default (off), the mouse
#   wheel never reaches tmux's own scrollback -- and xterm.js has none of
#   its own, since tmux draws on its alternate screen. Claude Code prints
#   to the normal screen. Codex used to run on the alternate screen with
#   mouse tracking on (issue #375); the system config now sets
#   alternate_screen = "never" so it also prints to the normal screen and
#   tmux handles mouse and selection. Opencode only could be scrolled
#   before because its TUI turns on mouse tracking itself. With "on", the
#   wheel enters copy-mode and scrolls tmux's history, and a plain drag
#   becomes a tmux selection that set-clipboard turns into OSC 52 on
#   release. tmux still hands mouse events to an app that asks for them
#   (the opencode TUI), so opencode behaves as before. Shift+drag
#   (Option+drag on Mac) still forces a raw xterm.js selection -- the way
#   to copy on a page that doesn't handle OSC 52, such as the instance's
#   own public ttyd URL.
# - `set -g history-limit 20000`: tmux's default keeps only 2000 lines.
# The options are set before new-session (a new pane's history size comes
# from history-limit when the pane is created), and re-set harmlessly when
# -A attaches to an already-running session.
# - OPENCODE_TUI_CONFIG: opencode's default app_exit keybind is
#   "ctrl+c,ctrl+d,<leader>q", and quitting the TUI ends the tmux session
#   (it's the session's only process) -- so Ctrl+C meant as "copy" killed
#   the whole terminal. Exit on <leader>q (ctrl+x q) only. opencode merges
#   this file over the global tui.json, but under project-level ones; set
#   OPENCODE_TUI_CONFIG yourself (an env credential) to replace it.
if [ "${OPENCODE_ENABLE_TERMINAL:-false}" = "true" ]; then
    if [ -z "${OPENCODE_TUI_CONFIG:-}" ]; then
        OPENCODE_TUI_CONFIG="$XDG_STATE_HOME/opencode/agenthive-tui.json"
        printf '%s\n' '{"$schema":"https://opencode.ai/tui.json","keybinds":{"app_exit":"<leader>q"}}' >"$OPENCODE_TUI_CONFIG"
        export OPENCODE_TUI_CONFIG
    fi
    # Start the TUI in the same working directory as the web server (issue #623).
    _opencode_dir="${AGENT_WORKDIR:-/workspace}"
    if [ -n "${TTYD_CREDENTIAL:-}" ]; then
        # Issue #557: advertise OSC 8 hyperlink support so tmux passes links through to ttyd.
        ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -p 7681 -c "$TTYD_CREDENTIAL" tmux start-server \; set -as terminal-features ',xterm*:hyperlinks' \; set -g history-limit 20000 \; set -g mouse on \; set -g set-clipboard on \; new-session -A -s agent -c "$_opencode_dir" opencode &
    else
        # Issue #557: advertise OSC 8 hyperlink support so tmux passes links through to ttyd.
        ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -p 7681 tmux start-server \; set -as terminal-features ',xterm*:hyperlinks' \; set -g history-limit 20000 \; set -g mouse on \; set -g set-clipboard on \; new-session -A -s agent -c "$_opencode_dir" opencode &
    fi
fi

# Task mode (see templates/task-job.yaml): presence of this env var IS
# the mode switch, same "data presence drives behavior" idiom
# buildOpencodeConfigJSON already uses for LLM gateway activation -- not a
# separate flag to keep in sync. --auto: there's no human in this
# pod to approve anything, same reasoning --dangerously-skip-permissions
# gets in claude-entrypoint.sh's own task-mode branch. Returns (doesn't
# fall through to the persistent-mode exec below) so mode: persistent's
# behavior is completely untouched when this var is unset.
if [ -n "${AGENT_TASK_INSTRUCTIONS:-}" ]; then
    . /etc/agent-entrypoint/task-wait.sh
    cd "${AGENT_WORKDIR:-/workspace}" 2>/dev/null || cd /workspace 2>/dev/null || true
    exec opencode run --auto -- "$AGENT_TASK_INSTRUCTIONS"
fi

# Persistent mode: start in the workspace, same as Claude Code and Codex
# (issue #623). The chart sets workingDir and AGENT_WORKDIR, but the
# entrypoint cd's as well so the process cwd is correct even if the
# container runtime ignores workingDir.
cd "${AGENT_WORKDIR:-/workspace}" 2>/dev/null || cd /workspace 2>/dev/null || true
exec opencode "$@"
