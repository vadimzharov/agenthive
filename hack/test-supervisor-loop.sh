#!/bin/sh
# Test the real supervisor loop, charts/agenthive-instance/files/agent-supervisor.sh
# (#1018), under `set -eu` exactly like agent-entrypoint.sh runs it, with a
# fake agent_interactive_child shaped like the chart's (_helpers.tpl).
# Run by `go test ./charts/...`.
set -u
here=$(cd "$(dirname "$0")" && pwd)
SUPERVISOR="$here/../charts/agenthive-instance/files/agent-supervisor.sh"
[ -f "$SUPERVISOR" ] || { echo "missing $SUPERVISOR"; exit 1; }
pass=0
fail=0
ok() { pass=$((pass + 1)); printf '  PASS  %s\n' "$1"; }
bad() { fail=$((fail + 1)); printf '  FAIL  %s\n' "$1"; }
alive() { kill -0 "$1" 2>/dev/null; }
runs() { if [ -f "$tmpdir/runs" ]; then wc -l < "$tmpdir/runs" | tr -d ' '; else echo 0; fi; }
waitfor() { # waitfor <seconds> <command...>
    _n=$(($1 * 10)); shift
    while [ "$_n" -gt 0 ]; do "$@" && return 0; sleep 0.1; _n=$((_n - 1)); done
    return 1
}

tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT

# One runner for every case: same shell options as agent-entrypoint.sh.
cat > "$tmpdir/run.sh" <<'SCRIPT'
#!/bin/sh
set -eu
tmpdir=$1
mode=$2
SUPERVISOR=$3
_supervisor_pid_file="$tmpdir/sup.pid"
ttyd_pid=""
if [ "$mode" = ttyd ]; then
    sleep 60 &
    ttyd_pid=$!
    echo "$ttyd_pid" > "$tmpdir/ttyd.pid"
fi
. "$SUPERVISOR"
agent_interactive_child() {
    if [ "$mode" = crash ]; then
        sh -c 'echo run >> "$0"; exit 42' "$tmpdir/runs" &
    else
        sh -c 'echo run >> "$0"; exec sleep 60' "$tmpdir/runs" &
    fi
    child=$!
    rc=0
    wait "$child" || rc=$?
    return "$rc"
}
agent_supervise
SCRIPT

start() { # start <mode>: runs the supervisor, sets $sup
    rm -f "$tmpdir/runs" "$tmpdir/sup.pid" "$tmpdir/ttyd.pid" "$tmpdir/rc"
    ( sh "$tmpdir/run.sh" "$tmpdir" "$1" "$SUPERVISOR" </dev/null >/dev/null 2>&1; echo $? > "$tmpdir/rc" ) &
    waitfor 5 test -s "$tmpdir/sup.pid" || true
    sup=$(cat "$tmpdir/sup.pid" 2>/dev/null || echo 0)
}
runs_is() { [ "$(runs)" = "$1" ]; }
exited() { [ -s "$tmpdir/rc" ]; }

# 1-3: start, two HUP restarts, the supervisor (and so the container) survives.
start normal
if waitfor 5 runs_is 1 && alive "$sup"; then ok "starts the child once, writes the PID file"; else bad "start: runs=$(runs)"; fi
kill -HUP "$sup"
if waitfor 5 runs_is 2 && alive "$sup"; then ok "HUP restarts the child; supervisor survives (set -eu)"; else bad "HUP 1: runs=$(runs) alive=$(alive "$sup" && echo y || echo n)"; fi
kill -HUP "$sup"
if waitfor 5 runs_is 3 && alive "$sup"; then ok "second HUP restarts again"; else bad "HUP 2: runs=$(runs)"; fi
# 4: TERM exits 143, removes the PID file.
kill -TERM "$sup"
if waitfor 5 exited && [ "$(cat "$tmpdir/rc")" = 143 ] && [ ! -f "$tmpdir/sup.pid" ]; then ok "TERM exits 143 and removes the PID file"; else bad "TERM: rc=$(cat "$tmpdir/rc" 2>/dev/null)"; fi

# 5: a crashing child ends the supervisor with its exit code (no restart loop).
start crash
if waitfor 5 exited && [ "$(cat "$tmpdir/rc")" = 42 ] && runs_is 1; then ok "child crash exits with the child's code (42), no restart"; else bad "crash: rc=$(cat "$tmpdir/rc" 2>/dev/null) runs=$(runs)"; fi

# 6-7: ttyd survives a restart and gets TERM on shutdown.
start ttyd
waitfor 5 runs_is 1 || true
ttyd=$(cat "$tmpdir/ttyd.pid" 2>/dev/null || echo 0)
kill -HUP "$sup"
if waitfor 5 runs_is 2 && alive "$ttyd" && alive "$sup"; then ok "ttyd survives a HUP restart"; else bad "ttyd restart: runs=$(runs)"; fi
kill -TERM "$sup"
if waitfor 5 exited && ! waitfor 2 alive "$ttyd"; then ok "TERM stops ttyd too"; else bad "ttyd TERM: ttyd alive=$(alive "$ttyd" && echo y || echo n)"; fi

# 8: TERM right after HUP (restart window) still shuts down cleanly.
start normal
waitfor 5 runs_is 1 || true
kill -HUP "$sup"; kill -TERM "$sup"
if waitfor 5 exited && [ "$(cat "$tmpdir/rc")" = 143 ]; then ok "TERM during a restart exits 143"; else bad "restart-window TERM: rc=$(cat "$tmpdir/rc" 2>/dev/null)"; fi

printf '\n%d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
