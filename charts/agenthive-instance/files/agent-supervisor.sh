#!/bin/sh
# Supervisor loop for web agents (#1018).
# Sourced by agent-entrypoint.sh when agent_kind=web, which runs under
# `set -eu`: every command whose failure is expected (wait returning >128
# after a trapped signal, a crashed child) must be guarded with `|| ...`,
# or the shell exits and the whole container restarts.
#
# The caller provides agent_interactive_child(), which starts the agent
# command in the background, sets child=$! and waits for it, returning its
# exit status.
#
# The loop owns all signal handling:
#   HUP      -- sets the restart flag and sends TERM to $child; the loop
#               starts a new child once the old one is gone
#   TERM/INT -- forwards TERM to $child and to ttyd ($ttyd_pid, if set),
#               waits for the child, removes the PID file, exits 143

_supervisor_pid_file="${_supervisor_pid_file:-/tmp/agenthive-supervisor.pid}"
_restart_requested=0
child=""

agent_supervise() {
    echo $$ > "$_supervisor_pid_file"
    trap '_restart_requested=1; if [ -n "$child" ]; then kill -TERM "$child" 2>/dev/null || true; fi' HUP
    trap 'if [ -n "$child" ]; then kill -TERM "$child" 2>/dev/null || true; fi; if [ -n "${ttyd_pid:-}" ]; then kill -TERM "$ttyd_pid" 2>/dev/null || true; fi; if [ -n "$child" ]; then wait "$child" 2>/dev/null || true; fi; rm -f "$_supervisor_pid_file"; exit 143' TERM INT
    while true; do
        rc=0
        agent_interactive_child || rc=$?
        # wait returns early when a trapped signal fires; loop until the
        # child is really gone.
        while kill -0 "$child" 2>/dev/null; do sleep 0.1; done
        if [ "$_restart_requested" -ne 0 ]; then
            _restart_requested=0
            continue
        fi
        rm -f "$_supervisor_pid_file"
        exit "$rc"
    done
}
