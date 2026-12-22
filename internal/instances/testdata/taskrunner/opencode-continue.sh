#!/bin/sh
export LANG=C.UTF-8
export LC_ALL=C.UTF-8
TASK_DIR='/workspace/.agenthive/tasks/fedcba9876543210'
export TASK_DIR AGENTHIVE_HANDOFF_FILE='/workspace/.agenthive/tasks/fedcba9876543210/handoff.md' AGENTHIVE_HANDOFF_MAX_BYTES=8192
WORKDIR='/workspace/tasks/fedcba9876543210'
finish() { rc=$1; printf '%s\n' "$rc" > "$TASK_DIR/exit.tmp"; mv "$TASK_DIR/exit.tmp" "$TASK_DIR/exit.code"; exit "$rc"; }
mkdir -p "$WORKDIR" || finish 125
cd "$WORKDIR" || finish 125
AGENTHIVE_INSTRUCTIONS=$(cat "$TASK_DIR/instructions")
export AGENTHIVE_INSTRUCTIONS
if [ ! -s "$TASK_DIR/instructions" ]; then echo 'task setup: instructions file is empty'; finish 125; fi
printf '%s\n' '01234567-89ab-4cde-8fab-0123456789ab' > "$TASK_DIR/session.id"
# CLI command: opencode run --auto --format json --session '01234567-89ab-4cde-8fab-0123456789ab' -- "$AGENTHIVE_INSTRUCTIONS"
{ setsid sh -c 'printf '"'"'%s\n'"'"' "$$" > "$TASK_DIR/cli.pgid"; timeout -k 10s 3600s opencode run --auto --format json --session '"'"'01234567-89ab-4cde-8fab-0123456789ab'"'"' -- "$AGENTHIVE_INSTRUCTIONS" 2>&1; rc=$?; echo "$rc" > "$TASK_DIR/cli.rc"; : > "$TASK_DIR/cli.done"; exit "$rc"' ; } | awk -v sidfile="$TASK_DIR/session.id" '
function jstr(line, key,    i, c, n, out, h) {
  i = index(line, "\"" key "\":\"")
  if (i == 0) return ""
  i += length(key) + 4
  out = ""
  n = length(line)
  while (i <= n) {
    c = substr(line, i, 1)
    if (c == "\"") return out
    if (c == "\\") {
      i++
      c = substr(line, i, 1)
      if (c == "n") out = out "\n"
      else if (c == "t") out = out "\t"
      else if (c == "r") out = out "\r"
      else if (c == "b" || c == "f") out = out
      else if (c == "u") {
        h = tolower(substr(line, i + 1, 4))
        if (substr(h, 1, 2) == "00" && hexval(substr(h, 3, 2)) < 128) out = out sprintf("%c", hexval(substr(h, 3, 2)))
        else out = out "\\u" substr(line, i + 1, 4)
        i += 4
      } else out = out c
    } else out = out c
    i++
  }
  return out
}
function hexval(h,    v, k, d) {
  v = 0
  for (k = 1; k <= length(h); k++) {
    d = index("0123456789abcdef", substr(h, k, 1)) - 1
    v = v * 16 + d
  }
  return v
}
BEGIN { have_sid = 0; getline existing < sidfile; if (existing != "") have_sid = 1; close(sidfile) }
substr($0, 1, 1) != "{" { print; fflush(); next }
{
  if (!have_sid) {
    sid = jstr($0, "sessionID")
    if (sid != "") { print sid > sidfile; close(sidfile); have_sid = 1 }
  }
  if (index($0, "\"type\":\"text\"") && index($0, "\"text\":\"")) {
    print jstr($0, "text"); fflush()
  } else if (index($0, "\"type\":\"error\"")) {
    msg = jstr($0, "message")
    if (msg == "") msg = $0
    print "opencode error: " msg; fflush()
  }
}
' & adapter_pid=$!
while [ ! -s "$TASK_DIR/cli.pgid" ]; do sleep 0.1; done; cli_pid=$(cat "$TASK_DIR/cli.pgid")
deadline=$(($(date +%s) + 3600))
sh -c '
pgid=$1 handoff=$2 max_bytes=$3 output=$4 idle=$5 deadline=$6 marker=$7 poll=$8 grace=$9 done_file=${10}
last_size=0
[ -f "$output" ] && last_size=$(wc -c < "$output" | tr -d '"'"' '"'"')
last_change=$(date +%s)
while :; do
  [ ! -f "$done_file" ] || exit 0
  if ! kill -0 "-$pgid" 2>/dev/null; then exit 0; fi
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
    kill -TERM "-$pgid" 2>/dev/null || :
    sleep "$grace"
    kill -KILL "-$pgid" 2>/dev/null || :
    exit 0
  fi
  sleep "$poll"
done
' watcher "$cli_pid" "$AGENTHIVE_HANDOFF_FILE" "$AGENTHIVE_HANDOFF_MAX_BYTES" "$TASK_DIR/out.log" 300 "$deadline" "$TASK_DIR/ended-by" 3 10 "$TASK_DIR/cli.done" & watcher_pid=$!
wait "$adapter_pid"; wait "$watcher_pid"; rc=$(cat "$TASK_DIR/cli.rc" 2>/dev/null); [ ! -f "$TASK_DIR/ended-by" ] || rc=0; finish "${rc:-1}"
