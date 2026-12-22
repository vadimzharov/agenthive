#!/bin/sh
# Handoff watcher (#1166), shared by persistent-agent tasks (runner.sh) and
# task-mode agents (agent_task). It ends the task's CLI when the handoff file
# is valid and either the CLI has printed nothing for $idle seconds or the
# task's deadline is less than 30 seconds away.
#
# $1 sid: the session the CLI was started in (setsid; also its process group).
# "Ending" means TERM, then KILL after $grace seconds, to every process in that
# session and every descendant of its processes: GNU timeout and some CLIs
# move children into their own process group, and a background job can start
# its own session, so a process-group kill alone would miss them.
#
# ${11} (optional): a PID outside the session to TERM 5 seconds after the
# kill, for task-mode agents: the tee/projector reading the CLI's output,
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
  printf '%s' "$ps_list" | awk -v sid="$sid" -v self="$$" '
    { pid[NR] = $1; ppid[NR] = $2; s[NR] = $3; if ($3 == sid) hit[$1] = 1 }
    END {
      do {
        changed = 0
        for (i = 1; i <= NR; i++) if (!(pid[i] in hit) && (ppid[i] in hit)) { hit[pid[i]] = 1; changed = 1 }
      } while (changed)
      for (p in hit) if (p != self) print p
    }'
}

signal_session() {
  pids=$(session_pids)
  [ -n "$pids" ] || return 1
  # shellcheck disable=SC2086
  kill "-$1" $pids 2>/dev/null || :
  return 0
}

# No session recorded (the CLI exited before it could write one): nothing to watch.
case "$sid" in ''|0|*[!0-9]*) exit 0 ;; esac

last_size=0
[ -f "$output" ] && last_size=$(wc -c < "$output" | tr -d ' ')
last_change=$(date +%s)
while :; do
  [ ! -f "$done_file" ] || exit 0
  [ -n "$(session_pids)" ] || exit 0
  size=0
  [ -f "$output" ] && size=$(wc -c < "$output" | tr -d ' ')
  now=$(date +%s)
  if [ "$size" != "$last_size" ]; then last_size=$size; last_change=$now; fi
  valid=0
  if [ -s "$handoff" ]; then
    handoff_size=$(wc -c < "$handoff" | tr -d ' ')
    clean_size=$(LC_ALL=C tr -d '\000' < "$handoff" | wc -c | tr -d ' ')
    if [ "$handoff_size" -gt 0 ] && [ "$handoff_size" -le "$max_bytes" ] && [ "$clean_size" -eq "$handoff_size" ]; then valid=1; fi
  fi
  near_deadline=0
  [ "$deadline" -gt 0 ] && [ "$now" -gt "$((deadline - 30))" ] && near_deadline=1
  if [ "$valid" -eq 1 ] && { [ "$((now - last_change))" -ge "$idle" ] || [ "$near_deadline" -eq 1 ]; }; then
    printf '%s\n' handoff > "$marker"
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
