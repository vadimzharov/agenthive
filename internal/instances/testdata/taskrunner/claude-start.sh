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
