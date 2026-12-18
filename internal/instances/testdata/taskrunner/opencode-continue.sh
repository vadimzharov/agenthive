#!/bin/sh
export LANG=C.UTF-8
export LC_ALL=C.UTF-8
TASK_DIR='/workspace/.agenthive/tasks/fedcba9876543210'
export AGENTHIVE_HANDOFF_FILE='/workspace/.agenthive/tasks/fedcba9876543210/handoff.md' AGENTHIVE_HANDOFF_MAX_BYTES=8192
WORKDIR='/workspace/tasks/fedcba9876543210'
finish() { rc=$1; printf '%s\n' "$rc" > "$TASK_DIR/exit.tmp"; mv "$TASK_DIR/exit.tmp" "$TASK_DIR/exit.code"; exit "$rc"; }
mkdir -p "$WORKDIR" || finish 125
cd "$WORKDIR" || finish 125
AGENTHIVE_INSTRUCTIONS=$(cat "$TASK_DIR/instructions")
export AGENTHIVE_INSTRUCTIONS
if [ ! -s "$TASK_DIR/instructions" ]; then echo 'task setup: instructions file is empty'; finish 125; fi
printf '%s\n' '01234567-89ab-4cde-8fab-0123456789ab' > "$TASK_DIR/session.id"
{ timeout -k 10s 3600s opencode run --auto --format json --session '01234567-89ab-4cde-8fab-0123456789ab' -- "$AGENTHIVE_INSTRUCTIONS" 2>&1; echo $? > "$TASK_DIR/cli.rc"; } | tee "$TASK_DIR/events.jsonl" | awk -v sidfile="$TASK_DIR/session.id" '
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
'
rc=$(cat "$TASK_DIR/cli.rc" 2>/dev/null); finish "${rc:-1}"
