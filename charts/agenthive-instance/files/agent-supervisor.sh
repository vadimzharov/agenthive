#!/bin/sh
# Supervisor loop for web agents (#1018).
# Sourced by agent-entrypoint.sh when agent_kind=web.
# The caller provides agent_interactive_child() which starts the agent
# command in the background and sets child=$!.
#
# The loop owns all signal handling:
#   HUP — sets restart flag, sends TERM to $child
#   TERM/INT — forwards TERM to $child and ttyd ($ttyd_pid if set),
#              waits for child, removes PID file, exits 143
#
# The agent_interactive_child function must NOT install its own traps
# or call trap -. The loop manages all traps.

_supervisor_pid_file="/tmp/agenthive-supervisor.pid"
_restart_requested=0

# ttyd_pid is set by the caller (agent-entrypoint.sh) so the loop can
# forward TERM to it on shutdown.

agent_supervise() {
    echo $$ > "$_supervisor_pid_file"
    trap '_restart_requested=1; kill -TERM "$child" 2>/dev/null || true' HUP
    trap 'kill -TERM "$child" 2>/dev/null || true; if [ -n "${ttyd_pid:-}" ]; then kill -TERM "$ttyd_pid" 2>/dev/null || true; fi; wait "$child" 2>/dev/null || true; rm -f "$_supervisor_pid_file"; exit 143' TERM INT
    while true; do
        agent_interactive_child
        rc=$?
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
