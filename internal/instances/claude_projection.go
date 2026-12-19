package instances

import "github.com/vadimzharov/agenthive/api/v1alpha1"

// claudeProjectNode reads Claude Code's verbose stream-json output and emits
// the text an agent owner needs while a task is running. Raw tool results are
// omitted, and thinking blocks are clipped before being included.
const claudeProjectNode = `
const readline = require("node:readline");
const fs = require("node:fs");
const sidFile = process.argv[1];
const rl = readline.createInterface({input: process.stdin});
let lastAssistant = "";
let finalResult = "";
function emit(s) { if (s !== "") process.stdout.write(s + "\n"); }
function firstLine(s) { return String(s || "").split(/\r?\n/, 1)[0]; }
function clipped(s) {
  s = String(s || "").replace(/\s+/g, " ").trim();
  return s.length > 120 ? s.slice(0, 117) + "..." : s;
}
function clippedThinking(s) {
  s = String(s || "").replace(/\s+/g, " ").trim();
  const chars = Array.from(s);
  return chars.length > 300 ? chars.slice(0, 300).join("") + "..." : s;
}
function textOf(value) {
  if (typeof value === "string") return value;
  if (Array.isArray(value)) return value.map(x => typeof x === "string" ? x : x.text || "").join("\n");
  return "";
}
rl.on("line", raw => {
  let e;
  try { e = JSON.parse(raw); } catch { emit(raw); return; }
  if (!e || typeof e !== "object") { emit(raw); return; }
  if (sidFile && e.session_id) {
    try { if (!fs.readFileSync(sidFile, "utf8").trim()) fs.writeFileSync(sidFile, e.session_id + "\n"); }
    catch { try { fs.writeFileSync(sidFile, e.session_id + "\n"); } catch {} }
  }
  if (e.type === "assistant") {
    for (const block of e.message?.content || []) {
      if (block.type === "text") {
        emit(block.text || "");
        lastAssistant = String(block.text || "").trim();
      } else if (block.type === "thinking") {
        const thought = clippedThinking(block.thinking);
        if (thought) emit("Thinking: " + thought);
      } else if (block.type === "tool_use") {
        const input = block.input || {};
        const name = block.name || "Tool";
        const path = /^(Edit|Read|Write)$/.test(name) ? (input.file_path || input.path) : "";
        const detail = path ? clipped(path) : (clipped(input.description) || clipped(input.command));
        emit("> " + name + (detail ? ": " + detail : ""));
      }
    }
  } else if (e.type === "user") {
    for (const block of e.message?.content || []) {
      if (block.type === "tool_result" && block.is_error) {
        const message = firstLine(textOf(block.content));
        if (message) emit("Error: " + message);
      }
    }
  } else if (e.type === "result" && typeof e.result === "string") {
    finalResult = e.result.trim();
  }
});
rl.on("close", () => {
  if (finalResult && finalResult !== lastAssistant) emit(finalResult);
});
`

type claudeAdapter struct{}

func (claudeAdapter) RenderFiles(_ StoredSpec, _ []v1alpha1.AgentFileSpec) (map[string]string, error) {
	return map[string]string{}, nil
}

func (claudeAdapter) TaskOutputCommand(sessionFile string) string {
	return "node -e " + shArg(claudeProjectNode) + " " + sessionFile
}

func (claudeAdapter) TaskArgs() []string {
	return []string{"--output-format", "stream-json", "--verbose"}
}
