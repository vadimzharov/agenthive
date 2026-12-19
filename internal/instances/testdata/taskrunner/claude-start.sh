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
{ timeout -k 10s 3600s claude -p --dangerously-skip-permissions --output-format stream-json --verbose --session-id '01234567-89ab-4cde-8fab-0123456789ab' -- "$AGENTHIVE_INSTRUCTIONS" 2>&1; echo $? > "$TASK_DIR/cli.rc"; } | tee "$TASK_DIR/events.jsonl" | node -e "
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
" "$TASK_DIR/session.id"
rc=$(cat "$TASK_DIR/cli.rc" 2>/dev/null); finish "${rc:-1}"
