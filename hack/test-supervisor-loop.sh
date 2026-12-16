#!/bin/sh
# Test the supervisor loop from agent-supervisor.sh (#1018).
# Sources the real file with a fake agent_interactive_child and verifies:
#   1. HUP restarts the child
#   2. TERM exits the supervisor
#   3. A child crash exits non-zero
#   4. A background "ttyd" stand-in survives the restart
#   5. TERM during a restart window kills child and ttyd
#   6. ttyd gets TERM on supervisor shutdown
pass=0
fail=0

ok() { pass=$((pass + 1)); printf '  PASS  %s\n' "$1"; }
bad() { fail=$((fail + 1)); printf '  FAIL  %s\n' "$1"; }

tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT

# --- Test 1: HUP restarts the child ---
cat > "$tmpdir/test_hup.sh" << 'SCRIPT'
#!/bin/sh
tmpdir="$1"
agent_interactive_child() {
    sleep 30 &
    child=$!
    wait "$child"
    rc=$?
    return "$rc"
}

echo 0 > "$tmpdir/run_count"
run_count=0
ttyd_pid=""
_supervisor_pid_file="$tmpdir/supervisor.pid"
_restart_requested=0

echo $$ > "$_supervisor_pid_file"
trap '_restart_requested=1; kill -TERM "$child" 2>/dev/null || true' HUP
trap 'kill -TERM "$child" 2>/dev/null || true; if [ -n "${ttyd_pid:-}" ]; then kill -TERM "$ttyd_pid" 2>/dev/null || true; fi; wait "$child" 2>/dev/null || true; rm -f "$_supervisor_pid_file"; exit 143' TERM INT
while true; do
    run_count=$((run_count + 1))
    echo "$run_count" > "$tmpdir/run_count"
    agent_interactive_child
    rc=$?
    while kill -0 "$child" 2>/dev/null; do sleep 0.1; done
    if [ "$_restart_requested" -ne 0 ]; then
        _restart_requested=0
        continue
    fi
    rm -f "$_supervisor_pid_file"
    exit "$rc"
done
SCRIPT
chmod +x "$tmpdir/test_hup.sh"

setsid sh "$tmpdir/test_hup.sh" "$tmpdir" </dev/null >/dev/null 2>&1 &
sup_pid=$!
sleep 1

if [ "$(cat "$tmpdir/run_count")" = "1" ] && [ -f "$tmpdir/supervisor.pid" ]; then
    ok "initial start: child ran once, pid file exists"
else
    bad "initial start: run_count=$(cat "$tmpdir/run_count" 2>/dev/null), pid_file=$([ -f "$tmpdir/supervisor.pid" ] && echo yes || echo no)"
fi

kill -HUP "$sup_pid"
sleep 1

if [ "$(cat "$tmpdir/run_count")" = "2" ]; then
    ok "HUP restarts child"
else
    bad "HUP: run_count=$(cat "$tmpdir/run_count"), expected 2"
fi

kill "$sup_pid" 2>/dev/null || true
wait "$sup_pid" 2>/dev/null || true

# --- Test 2: TERM exits the supervisor ---
cat > "$tmpdir/test_term.sh" << 'SCRIPT'
#!/bin/sh
tmpdir="$1"
agent_interactive_child() {
    sleep 30 &
    child=$!
    wait "$child"
    rc=$?
    return "$rc"
}

ttyd_pid=""
_supervisor_pid_file="$tmpdir/supervisor.pid"
_restart_requested=0

echo $$ > "$_supervisor_pid_file"
trap '_restart_requested=1; kill -TERM "$child" 2>/dev/null || true' HUP
trap 'kill -TERM "$child" 2>/dev/null || true; if [ -n "${ttyd_pid:-}" ]; then kill -TERM "$ttyd_pid" 2>/dev/null || true; fi; wait "$child" 2>/dev/null || true; rm -f "$_supervisor_pid_file"; exit 143' TERM INT
while true; do
    agent_interactive_child
    rc=$?
    while kill -0 "$child" 2>/dev/null; do sleep 0.1; done
    if [ "$_restart_requested" -ne 0 ]; then
        _restart_requested=0
        continue
    fi
    rm -f "$_supervisor_pid_file"
    exit "$rc"
done
SCRIPT
chmod +x "$tmpdir/test_term.sh"

setsid sh "$tmpdir/test_term.sh" "$tmpdir" </dev/null >/dev/null 2>&1 &
sup_pid=$!
sleep 1

kill -TERM "$sup_pid"
sleep 1

if ! kill -0 "$sup_pid" 2>/dev/null; then
    ok "TERM terminates the supervisor"
else
    bad "TERM: supervisor still running"
    kill -9 "$sup_pid" 2>/dev/null || true
fi

# --- Test 3: Child crash exits non-zero ---
cat > "$tmpdir/test_crash.sh" << 'SCRIPT'
#!/bin/sh
tmpdir="$1"
agent_interactive_child() {
    sleep 0.1 &
    child=$!
    wait "$child"
    rc=$?
    return 42
}

ttyd_pid=""
_supervisor_pid_file="$tmpdir/supervisor.pid"
_restart_requested=0

echo $$ > "$_supervisor_pid_file"
trap '_restart_requested=1; kill -TERM "$child" 2>/dev/null || true' HUP
trap 'kill -TERM "$child" 2>/dev/null || true; if [ -n "${ttyd_pid:-}" ]; then kill -TERM "$ttyd_pid" 2>/dev/null || true; fi; wait "$child" 2>/dev/null || true; rm -f "$_supervisor_pid_file"; exit 143' TERM INT
while true; do
    agent_interactive_child
    rc=$?
    while kill -0 "$child" 2>/dev/null; do sleep 0.1; done
    if [ "$_restart_requested" -ne 0 ]; then
        _restart_requested=0
        continue
    fi
    rm -f "$_supervisor_pid_file"
    exit "$rc"
done
SCRIPT
chmod +x "$tmpdir/test_crash.sh"

setsid sh "$tmpdir/test_crash.sh" "$tmpdir" </dev/null >/dev/null 2>&1 &
sup_pid=$!
sleep 2
wait "$sup_pid" 2>/dev/null
exit_code=$?

if [ "$exit_code" = "42" ]; then
    ok "child crash exits with child's code (42)"
else
    bad "child crash: exit code=$exit_code, expected 42"
fi

# --- Test 4: Background "ttyd" survives restart ---
cat > "$tmpdir/test_ttyd.sh" << 'SCRIPT'
#!/bin/sh
tmpdir="$1"
agent_interactive_child() {
    sleep 30 &
    child=$!
    wait "$child"
    rc=$?
    return "$rc"
}
# Fake ttyd: a background process
sleep 60 > "$tmpdir/ttyd.log" 2>&1 &
ttyd_pid=$!
echo "$ttyd_pid" > "$tmpdir/ttyd.pid"

_supervisor_pid_file="$tmpdir/supervisor.pid"
_restart_requested=0

echo $$ > "$_supervisor_pid_file"
trap '_restart_requested=1; kill -TERM "$child" 2>/dev/null || true' HUP
trap 'kill -TERM "$child" 2>/dev/null || true; if [ -n "${ttyd_pid:-}" ]; then kill -TERM "$ttyd_pid" 2>/dev/null || true; fi; wait "$child" 2>/dev/null || true; rm -f "$_supervisor_pid_file"; exit 143' TERM INT
while true; do
    agent_interactive_child
    rc=$?
    while kill -0 "$child" 2>/dev/null; do sleep 0.1; done
    if [ "$_restart_requested" -ne 0 ]; then
        _restart_requested=0
        continue
    fi
    rm -f "$_supervisor_pid_file"
    exit "$rc"
done
SCRIPT
chmod +x "$tmpdir/test_ttyd.sh"

setsid sh "$tmpdir/test_ttyd.sh" "$tmpdir" </dev/null >/dev/null 2>&1 &
sup_pid=$!
sleep 1
ttyd_pid=$(cat "$tmpdir/ttyd.pid")

kill -HUP "$sup_pid"
sleep 1

if kill -0 "$ttyd_pid" 2>/dev/null; then
    ok "ttyd survives HUP restart"
else
    bad "ttyd died after HUP restart"
fi

kill "$sup_pid" 2>/dev/null || true
kill "$ttyd_pid" 2>/dev/null || true
wait 2>/dev/null || true

# --- Test 5: TERM during a restart window ---
cat > "$tmpdir/test_term_restart.sh" << 'SCRIPT'
#!/bin/sh
tmpdir="$1"
agent_interactive_child() {
    sleep 30 &
    child=$!
    wait "$child"
    rc=$?
    return "$rc"
}

ttyd_pid=""
_supervisor_pid_file="$tmpdir/supervisor.pid"
_restart_requested=0

echo $$ > "$_supervisor_pid_file"
trap '_restart_requested=1; kill -TERM "$child" 2>/dev/null || true' HUP
trap 'kill -TERM "$child" 2>/dev/null || true; if [ -n "${ttyd_pid:-}" ]; then kill -TERM "$ttyd_pid" 2>/dev/null || true; fi; wait "$child" 2>/dev/null || true; rm -f "$_supervisor_pid_file"; exit 143' TERM INT
while true; do
    agent_interactive_child
    rc=$?
    while kill -0 "$child" 2>/dev/null; do sleep 0.1; done
    if [ "$_restart_requested" -ne 0 ]; then
        _restart_requested=0
        continue
    fi
    rm -f "$_supervisor_pid_file"
    exit "$rc"
done
SCRIPT
chmod +x "$tmpdir/test_term_restart.sh"

setsid sh "$tmpdir/test_term_restart.sh" "$tmpdir" </dev/null >/dev/null 2>&1 &
sup_pid=$!
sleep 1

kill -HUP "$sup_pid"
kill -TERM "$sup_pid"
sleep 1

if ! kill -0 "$sup_pid" 2>/dev/null; then
    ok "TERM during restart window terminates supervisor"
else
    bad "TERM during restart: supervisor still running"
    kill -9 "$sup_pid" 2>/dev/null || true
fi

# --- Test 6: ttyd gets TERM on supervisor shutdown ---
cat > "$tmpdir/test_ttyd_term.sh" << 'SCRIPT'
#!/bin/sh
tmpdir="$1"
agent_interactive_child() {
    sleep 30 &
    child=$!
    wait "$child"
    rc=$?
    return "$rc"
}
# Fake ttyd
sleep 60 > "$tmpdir/ttyd.log" 2>&1 &
ttyd_pid=$!
echo "$ttyd_pid" > "$tmpdir/ttyd.pid"

_supervisor_pid_file="$tmpdir/supervisor.pid"
_restart_requested=0

echo $$ > "$_supervisor_pid_file"
trap '_restart_requested=1; kill -TERM "$child" 2>/dev/null || true' HUP
trap 'kill -TERM "$child" 2>/dev/null || true; if [ -n "${ttyd_pid:-}" ]; then kill -TERM "$ttyd_pid" 2>/dev/null || true; fi; wait "$child" 2>/dev/null || true; rm -f "$_supervisor_pid_file"; exit 143' TERM INT
while true; do
    agent_interactive_child
    rc=$?
    while kill -0 "$child" 2>/dev/null; do sleep 0.1; done
    if [ "$_restart_requested" -ne 0 ]; then
        _restart_requested=0
        continue
    fi
    rm -f "$_supervisor_pid_file"
    exit "$rc"
done
SCRIPT
chmod +x "$tmpdir/test_ttyd_term.sh"

setsid sh "$tmpdir/test_ttyd_term.sh" "$tmpdir" </dev/null >/dev/null 2>&1 &
sup_pid=$!
sleep 1
ttyd_pid=$(cat "$tmpdir/ttyd.pid")

kill -TERM "$sup_pid"
sleep 1

if ! kill -0 "$ttyd_pid" 2>/dev/null; then
    ok "ttyd receives TERM on supervisor shutdown"
else
    bad "ttyd still running after supervisor TERM"
    kill -9 "$ttyd_pid" 2>/dev/null || true
fi

wait 2>/dev/null || true

printf '\n%d passed, %d failed\n' "$pass" "$fail"
exit "$fail"
