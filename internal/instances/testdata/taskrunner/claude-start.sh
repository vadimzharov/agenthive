#!/bin/sh
export LANG=C.UTF-8
export LC_ALL=C.UTF-8
TASK_DIR='/workspace/.agenthive/tasks/fedcba9876543210'
export TASK_DIR AGENTHIVE_HANDOFF_FILE='/workspace/.agenthive/tasks/fedcba9876543210/handoff.md' AGENTHIVE_HANDOFF_MAX_BYTES=8192
WORKDIR='/workspace/tasks/fedcba9876543210'
AH_BIN=''; if [ -x /opt/agenthive/cli/ah ]; then AH_BIN=/opt/agenthive/cli/ah; else AH_BIN=$(command -v ah 2>/dev/null || :); fi
if [ -n "$AH_BIN" ] && timeout -k 1s 2s "$AH_BIN" run ended --check >/dev/null 2>&1; then : > "$TASK_DIR/run-ended-supported"; fi
report_run_ended() { [ ! -f "$TASK_DIR/run-ended-supported" ] || timeout -k 1s 14s "$AH_BIN" run ended 'fedcba9876543210' >/dev/null 2>&1 || :; }
finish() { rc=$1; printf '%s\n' "$rc" > "$TASK_DIR/exit.tmp"; mv "$TASK_DIR/exit.tmp" "$TASK_DIR/exit.code"; report_run_ended; exit "$rc"; }
mkdir -p "$WORKDIR" || finish 125
cd "$WORKDIR" || finish 125
AGENTHIVE_INSTRUCTIONS=$(cat "$TASK_DIR/instructions")
export AGENTHIVE_INSTRUCTIONS
if [ ! -s "$TASK_DIR/instructions" ]; then echo 'task setup: instructions file is empty'; finish 125; fi
printf '%s\n' '01234567-89ab-4cde-8fab-0123456789ab' > "$TASK_DIR/session.id"
# CLI command: claude -p --dangerously-skip-permissions --output-format stream-json --verbose --session-id '01234567-89ab-4cde-8fab-0123456789ab' -- "$AGENTHIVE_INSTRUCTIONS"
{ setsid sh -c 'printf '"'"'%s\n'"'"' "$$" > "$TASK_DIR/cli.pgid"; timeout -k 10s 3600s claude -p --dangerously-skip-permissions --output-format stream-json --verbose --session-id '"'"'01234567-89ab-4cde-8fab-0123456789ab'"'"' -- "$AGENTHIVE_INSTRUCTIONS" 2>&1; rc=$?; echo "$rc" > "$TASK_DIR/cli.rc"; : > "$TASK_DIR/cli.done"; exit "$rc"' ; } | node -e "
const readline = require(\"node:readline\");
const fs = require(\"node:fs\");
const sidFile = process.argv[1];
const rl = readline.createInterface({input: process.stdin});
let lastAssistant = \"\";
let finalResult = \"\";
function emit(s) { if (s !== \"\") process.stdout.write(s + \"\\n\"); }
function firstLine(s) { return String(s || \"\").split(/\\r?\\n/, 1)[0]; }
function clipped(s) {
  s = String(s || \"\").replace(/\\s+/g, \" \").trim();
  return s.length > 120 ? s.slice(0, 117) + \"...\" : s;
}
function clippedThinking(s) {
  s = String(s || \"\").replace(/\\s+/g, \" \").trim();
  const chars = Array.from(s);
  return chars.length > 300 ? chars.slice(0, 300).join(\"\") + \"...\" : s;
}
function textOf(value) {
  if (typeof value === \"string\") return value;
  if (Array.isArray(value)) return value.map(x => typeof x === \"string\" ? x : x.text || \"\").join(\"\\n\");
  return \"\";
}
rl.on(\"line\", raw => {
  let e;
  try { e = JSON.parse(raw); } catch { emit(raw); return; }
  if (!e || typeof e !== \"object\") { emit(raw); return; }
  if (sidFile && e.session_id) {
    try { if (!fs.readFileSync(sidFile, \"utf8\").trim()) fs.writeFileSync(sidFile, e.session_id + \"\\n\"); }
    catch { try { fs.writeFileSync(sidFile, e.session_id + \"\\n\"); } catch {} }
  }
  if (e.type === \"assistant\") {
    for (const block of e.message?.content || []) {
      if (block.type === \"text\") {
        emit(block.text || \"\");
        lastAssistant = String(block.text || \"\").trim();
      } else if (block.type === \"thinking\") {
        const thought = clippedThinking(block.thinking);
        if (thought) emit(\"Thinking: \" + thought);
      } else if (block.type === \"tool_use\") {
        const input = block.input || {};
        const name = block.name || \"Tool\";
        const path = /^(Edit|Read|Write)$/.test(name) ? (input.file_path || input.path) : \"\";
        const detail = path ? clipped(path) : (clipped(input.description) || clipped(input.command));
        emit(\"> \" + name + (detail ? \": \" + detail : \"\"));
      }
    }
  } else if (e.type === \"user\") {
    for (const block of e.message?.content || []) {
      if (block.type === \"tool_result\" && block.is_error) {
        const message = firstLine(textOf(block.content));
        if (message) emit(\"Error: \" + message);
      }
    }
  } else if (e.type === \"result\" && typeof e.result === \"string\") {
    finalResult = e.result.trim();
  }
});
rl.on(\"close\", () => {
  if (finalResult && finalResult !== lastAssistant) emit(finalResult);
});
" "$TASK_DIR/session.id" & adapter_pid=$!
i=0; while [ ! -s "$TASK_DIR/cli.pgid" ] && [ "$i" -lt 100 ] && [ ! -f "$TASK_DIR/cli.done" ]; do sleep 0.1; i=$((i + 1)); done; cli_sid=$(cat "$TASK_DIR/cli.pgid" 2>/dev/null || echo 0)
deadline=$(($(date +%s) + 3600))
sh -c '# Handoff watcher (#1166), shared by persistent-agent tasks (runner.sh) and
# task-mode agents (agent_task). It ends the task'"'"'s CLI when the handoff file
# is valid and either the CLI has printed nothing for $idle seconds or the
# task'"'"'s deadline is less than 30 seconds away.
#
# $1 sid: the session the CLI was started in (setsid; also its process group).
# "Ending" means TERM, then KILL after $grace seconds, to every process in that
# session and every descendant of its processes: GNU timeout and some CLIs
# move children into their own process group, and a background job can start
# its own session, so a process-group kill alone would miss them.
#
# ${11} (optional): a PID outside the session to TERM 5 seconds after the
# kill, for task-mode agents: the tee/projector reading the CLI'"'"'s output,
# which would otherwise wait for a process that escaped the session and
# still holds the pipe.
sid=$1 handoff=$2 max_bytes=$3 output=$4 idle=$5 deadline=$6 marker=$7 poll=$8 grace=$9 done_file=${10} reader=${11:-}

# The PIDs in session $sid plus all their descendants, one per line.
session_pids() {
  ps_list=""
  for stat in /proc/[0-9]*/stat; do
    line=$(cat "$stat" 2>/dev/null) || continue
    pid=${line%% *}
    rest=${line##*) }
    # rest: state ppid pgrp session ...
    set -f
    set -- $rest
    set +f
    ps_list="$ps_list$pid $2 $4
"
  done
  printf '"'"'%s'"'"' "$ps_list" | awk -v sid="$sid" -v self="$$" '"'"'
    { pid[NR] = $1; ppid[NR] = $2; s[NR] = $3; if ($3 == sid) hit[$1] = 1 }
    END {
      do {
        changed = 0
        for (i = 1; i <= NR; i++) if (!(pid[i] in hit) && (ppid[i] in hit)) { hit[pid[i]] = 1; changed = 1 }
      } while (changed)
      for (p in hit) if (p != self) print p
    }'"'"'
}

signal_session() {
  pids=$(session_pids)
  [ -n "$pids" ] || return 1
  # shellcheck disable=SC2086
  kill "-$1" $pids 2>/dev/null || :
  return 0
}

# No session recorded (the CLI exited before it could write one): nothing to watch.
case "$sid" in '"'"''"'"'|0|*[!0-9]*) exit 0 ;; esac

last_size=0
[ -f "$output" ] && last_size=$(wc -c < "$output" | tr -d '"'"' '"'"')
last_change=$(date +%s)
while :; do
  [ ! -f "$done_file" ] || exit 0
  [ -n "$(session_pids)" ] || exit 0
  size=0
  [ -f "$output" ] && size=$(wc -c < "$output" | tr -d '"'"' '"'"')
  now=$(date +%s)
  if [ "$size" != "$last_size" ]; then last_size=$size; last_change=$now; fi
  valid=0
  if [ -s "$handoff" ]; then
    handoff_size=$(wc -c < "$handoff" | tr -d '"'"' '"'"')
    clean_size=$(LC_ALL=C tr -d '"'"'\000'"'"' < "$handoff" | wc -c | tr -d '"'"' '"'"')
    if [ "$handoff_size" -gt 0 ] && [ "$handoff_size" -le "$max_bytes" ] && [ "$clean_size" -eq "$handoff_size" ]; then valid=1; fi
  fi
  near_deadline=0
  [ "$deadline" -gt 0 ] && [ "$now" -gt "$((deadline - 30))" ] && near_deadline=1
  if [ "$valid" -eq 1 ] && { [ "$((now - last_change))" -ge "$idle" ] || [ "$near_deadline" -eq 1 ]; }; then
    printf '"'"'%s\n'"'"' handoff > "$marker"
    signal_session TERM || exit 0
    i=0
    while [ "$i" -lt "$grace" ] && [ -n "$(session_pids)" ]; do sleep 1; i=$((i + 1)); done
    signal_session KILL || :
    if [ -n "$reader" ]; then
      sleep 5
      kill -TERM "$reader" 2>/dev/null || :
    fi
    exit 0
  fi
  sleep "$poll"
done
' watcher "$cli_sid" "$AGENTHIVE_HANDOFF_FILE" "$AGENTHIVE_HANDOFF_MAX_BYTES" "$TASK_DIR/out.log" "${AGENTHIVE_TASK_IDLE_SECONDS:-300}" "$deadline" "$TASK_DIR/ended-by" "${AGENTHIVE_TASK_WATCH_POLL_SECONDS:-3}" 10 "$TASK_DIR/cli.done" & watcher_pid=$!
wait "$adapter_pid"; wait "$watcher_pid"; rc=$(cat "$TASK_DIR/cli.rc" 2>/dev/null); [ ! -f "$TASK_DIR/ended-by" ] || rc=0; finish "${rc:-1}"
