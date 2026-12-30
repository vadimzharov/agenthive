package instances

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/chatapi"
)

const taskPollInterval = 5 * time.Second
const taskReportPollInterval = time.Minute

var taskExecCheckTimeout = 15 * time.Second
var taskExecStartTimeout = 60 * time.Second
var taskOutputReadRetryLimit = 5 * time.Minute

func taskReadTimeoutKey(instanceID, taskID string) string {
	return instanceID + "/" + taskID
}

func (p *Provisioner) taskReadTimedOut(instanceID, taskID string, now time.Time) bool {
	key := taskReadTimeoutKey(instanceID, taskID)
	p.taskReadTimeoutsMu.Lock()
	defer p.taskReadTimeoutsMu.Unlock()
	if p.taskReadTimeouts == nil {
		p.taskReadTimeouts = make(map[string]time.Time)
	}
	started, ok := p.taskReadTimeouts[key]
	if !ok {
		p.taskReadTimeouts[key] = now
		return true
	}
	return now.Sub(started) < taskOutputReadRetryLimit
}

func (p *Provisioner) clearTaskReadTimeout(instanceID, taskID string) {
	p.taskReadTimeoutsMu.Lock()
	delete(p.taskReadTimeouts, taskReadTimeoutKey(instanceID, taskID))
	p.taskReadTimeoutsMu.Unlock()
}

func (p *Provisioner) runTaskExec(ctx context.Context, timeout time.Duration, target ShellTarget, command []string, stdin io.Reader) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return p.taskExec().Run(ctx, target, command, stdin)
}

// TaskExec is the non-interactive exec boundary used by the task controller.
// Tests can replace it without creating a pod exec stream.
type TaskExec interface {
	Run(context.Context, ShellTarget, []string, io.Reader) (string, error)
}

type podTaskExec struct{ p *Provisioner }

func (e podTaskExec) Run(ctx context.Context, target ShellTarget, command []string, stdin io.Reader) (string, error) {
	var stdout strings.Builder
	if err := e.p.execNonInteractive(ctx, target, command, stdin, &stdout); err != nil {
		return stdout.String(), err
	}
	return stdout.String(), nil
}

func (p *Provisioner) SetTaskExec(exec TaskExec) { p.taskExecutor = exec }
func (p *Provisioner) taskExec() TaskExec {
	if p.taskExecutor != nil {
		return p.taskExecutor
	}
	return podTaskExec{p: p}
}

var taskPrivateDir = func(id string) string { return "/workspace/.agenthive/tasks/" + id }

// taskPruneScript removes old direct child task directories after task creation.
// Running tasks without exit.code are protected for up to the new task's timeout.
const taskPruneScript = `root=$1; current=$2; keep=$3; timeout=$4
now=$(date +%s)
[ -d "$root" ] || exit 0
tmp=${TMPDIR:-/tmp}/agenthive-task-prune-$$
trap 'rm -f "$tmp"' EXIT HUP INT TERM
for dir in "$root"/*; do
  [ -d "$dir" ] && [ ! -L "$dir" ] || continue
  name=${dir##*/}
  case "$name" in
    *[!0123456789abcdef]*|'') continue ;;
  esac
  [ "${#name}" -eq 16 ] || continue
  mtime=$(stat -c %Y -- "$dir" 2>/dev/null) || continue
  printf '%s %s\n' "$mtime" "$name" >> "$tmp"
done
[ -f "$tmp" ] || exit 0
count=0
sort -rn "$tmp" | while read -r mtime name; do
  count=$((count + 1))
  [ "$name" = "$current" ] && continue
  dir=$root/$name
  if [ ! -f "$dir/exit.code" ] && [ $((now - mtime)) -lt "$timeout" ]; then continue; fi
  [ "$count" -le "$keep" ] && continue
  rm -rf -- "$dir"
done
`

func taskOutputPath(id string) string { return taskPrivateDir(id) + "/out.log" }

// taskFollowScript keeps the log follower tied to both the task and its
// requesting client. The marker is present in the wrapper and child command
// lines so cancellation can safely verify each PID before signaling it.
func taskFollowScript(taskID, marker string) string {
	return taskFollowScriptAt(taskPrivateDir(taskID), marker)
}

func taskFollowScriptAt(taskDir, marker string) string {
	return "d=" + shellQuote(taskDir) + "; marker=" + shellQuote(marker) + "\n" + taskFollowScriptBody
}

// taskFollowScriptBody streams out.log from the first line. While the task
// runs it prints only complete lines (wc -l counts newlines), so a line the
// writer has only half flushed is never printed early and then skipped.
// Once exit.code exists, checked before reading so every write that came
// before it is included, it prints the rest, a final partial line too, and
// exits. The PID file always holds just the wrapper and its current child;
// every process it starts carries the marker in its command line, which is
// what taskFollowCleanupScript checks before killing.
const taskFollowScriptBody = `pidfile="$d/follow.$marker.pid"; log="$d/out.log"
printf '%s\n' "$$" > "$pidfile"
trap 'rm -f "$pidfile"' EXIT
trap 'exit 0' HUP INT TERM
run() { "$@" & child=$!; printf '%s\n%s\n' "$$" "$child" > "$pidfile"; wait "$child"; }
next=1
while :; do
  if [ -f "$d/exit.code" ]; then
    run awk -v marker="$marker" -v first="$next" 'NR >= first { print }' "$log"
    exit 0
  fi
  end=$(wc -l < "$log" 2>/dev/null) || end=0
  end=$((end + 0))
  if [ "$end" -ge "$next" ]; then
    run awk -v marker="$marker" -v first="$next" -v last="$end" 'NR >= first && NR <= last { print }' "$log"
    next=$((end + 1))
  fi
  run sh -c 'trap "kill \$c 2>/dev/null; exit 0" HUP INT TERM; sleep 1 & c=$!; wait "$c"' "$marker"
done
`

func taskFollowCleanupScript() string {
	return `file="$1"; marker="$2"; [ -f "$file" ] || exit 0; while read p; do case "$p" in ''|*[!0-9]*) continue;; esac; [ "$p" = "$$" ] && continue; cmd=$(tr '\000' ' ' < "/proc/$p/cmdline" 2>/dev/null); case "$cmd" in *"$marker"*) kill "$p" 2>/dev/null || :;; esac; done < "$file"; rm -f "$file"`
}

func taskHandoffPath(id string) string { return taskPrivateDir(id) + "/handoff.md" }

func taskExitReason(code int) string {
	switch code {
	case 0:
		return ""
	case 124, 143:
		return "timed out"
	case 125:
		return "task setup failed"
	default:
		return ""
	}
}

func taskMonitorScript(id string) string {
	d := shellQuote(taskPrivateDir(id))
	return "d=" + d + "; auto() { if [ -f \"$d/autoContinue.round\" ]; then round=$(cat \"$d/autoContinue.round\"); reason=$(cat \"$d/autoContinue.stopReason\" 2>/dev/null || :); printf 'AUTO %s %s\\n' \"$round\" \"$reason\"; fi; }; if [ -f \"$d/exit.code\" ]; then printf 'EXIT '; cat \"$d/exit.code\"; auto; elif [ -f \"$d/pid\" ]; then p=$(cat \"$d/pid\"); live=0; match=0; reportable=0; [ ! -f \"$d/run-ended-supported\" ] || reportable=1; kill -0 -\"$p\" 2>/dev/null && live=1; cmd=$(tr '\\000' ' ' < /proc/$p/cmdline 2>/dev/null); case \"$cmd\" in *\"$d/runner.sh\"*) match=1;; esac; if [ \"$match\" = \"0\" ]; then for c in $(cat /proc/$p/task/$p/children 2>/dev/null); do case \"$(cat /proc/$c/cmdline 2>/dev/null)\" in *\"$d/runner.sh\"*) match=1; break;; esac; done; fi; printf 'RUN %s %s %s %s\\n' \"$p\" \"$live\" \"$match\" \"$reportable\"; auto; else echo LOST; auto; fi"
}

func taskMonitorRequeue(fields []string) time.Duration {
	if len(fields) > 4 && fields[0] == "RUN" && fields[4] == "1" {
		return taskReportPollInterval
	}
	return taskPollInterval
}

func taskCancelScript() string {
	return `dir="$1"
cli=$(cat "$dir/cli.pgid" 2>/dev/null)
case "$cli" in ''|*[!0-9]*) ;; *) kill -TERM -"$cli" 2>/dev/null || :; sleep 1; kill -KILL -"$cli" 2>/dev/null || :;; esac
p=$(cat "$dir/pid" 2>/dev/null)
case "$p" in ''|*[!0-9]*) ;; *) kill -TERM -"$p" 2>/dev/null || :; sleep 1; kill -KILL -"$p" 2>/dev/null || :;; esac
`
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func taskArgShell(arg string) string {
	if arg == `"$AGENTHIVE_INSTRUCTIONS"` {
		return arg
	}
	if arg == "__AGENTHIVE_AUTO_SESSION_ID__" {
		return `"$session_id"`
	}
	if validTaskSessionID.MatchString(arg) && (strings.HasPrefix(arg, "ses_") || regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`).MatchString(arg)) {
		return shellQuote(arg)
	}
	if regexp.MustCompile(`^[-A-Za-z0-9_./:]+$`).MatchString(arg) {
		return arg
	}
	return shArg(arg)
}

func newTaskSessionID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

var validTaskSessionID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func taskCommandShell(args []string) string {
	parts := make([]string, len(args))
	for i, arg := range args {
		parts[i] = taskArgShell(arg)
	}
	return strings.Join(parts, " ")
}

func continuingRequest(req TaskRequest) bool { return req.ContinueTask != "" || req.ContinueSession }

func validateAutoContinue(req TaskRequest, spec *v1alpha1.AgentDefinitionSpec) error {
	if req.AutoContinue == nil {
		return nil
	}
	if req.AutoContinue.MaxRounds < 1 || req.AutoContinue.MaxRounds > 20 {
		return fmt.Errorf("%w: autoContinue.maxRounds must be between 1 and 20", ErrTaskInvalid)
	}
	if !taskHandoffEnabled(req.Handoff) {
		return fmt.Errorf("%w: autoContinue requires handoff to be enabled", ErrTaskInvalid)
	}
	if spec == nil || spec.Task == nil || spec.Task.Session == nil {
		return fmt.Errorf("%w: autoContinue requires an agent definition with task.session", ErrTaskInvalid)
	}
	return nil
}

func taskCommand(spec *v1alpha1.AgentDefinitionSpec, sessionID string, continuing bool) ([]string, error) {
	if spec == nil || spec.Task == nil || len(spec.Task.Command) == 0 {
		return nil, fmt.Errorf("agent definition has no task command")
	}
	if continuing && (spec.Task.Session == nil || sessionID == "") {
		return nil, fmt.Errorf("agent definition does not support task continuation")
	}
	if sessionID != "" && !validTaskSessionID.MatchString(sessionID) {
		return nil, fmt.Errorf("invalid task session id")
	}
	ctx := map[string]interface{}{"sessionId": sessionID}
	args := make([]string, len(spec.Task.Command))
	for i, raw := range spec.Task.Command {
		rendered, err := renderDefinitionString(raw, ctx)
		if err != nil {
			return nil, err
		}
		args[i] = rendered
	}
	if spec.Task.Output == "adapter" {
		if a, ok := adapterFor(spec.Adapter).(taskOutputAdapter); ok {
			args = append(args, a.TaskArgs()...)
		}
	}
	var additions []string
	if spec.Task.Session != nil {
		configured := spec.Task.Session.StartArgs
		if continuing {
			configured = spec.Task.Session.ResumeArgs
		}
		if configured != nil {
			for _, raw := range configured.Args {
				rendered, err := renderDefinitionString(raw, ctx)
				if err != nil {
					return nil, err
				}
				additions = append(additions, rendered)
			}
			if configured.Position == "afterFirst" && len(args) > 0 {
				position := 1
				if len(args) > 1 {
					position = 2
				}
				args = append(append(append([]string{}, args[:position]...), additions...), args[position:]...)
				additions = nil
			}
		}
	}
	args = append(args, additions...)
	args = append(args, "--", `"$AGENTHIVE_INSTRUCTIONS"`)
	return args, nil
}

// openCodeProjectAwk turns `opencode run --format json` events into the
// plain text a task's output showed before (#482). Observed with opencode
// 1.19.6: one JSON object per line, each with "type" and "sessionID";
// assistant text is {"type":"text",...,"part":{"type":"text","text":"..."}}.
//   - the first sessionID is written to sidfile (only if sidfile is empty:
//     a continuation already knows its ID);
//   - text parts are printed with JSON escapes decoded;
//   - error events are printed as "opencode error: <message>";
//   - lines that aren't JSON objects (the CLI's stderr) pass through, so
//     errors like an unknown --session stay visible;
//   - other events (step_start, step_finish, tool parts) are dropped. The
//     event's own type is the first "type" in the line: a tool result can hold
//     {"type":"text"} parts of its own.
//
// POSIX/busybox awk only: the agent image has no jq unless the toolbox
// is on.
const openCodeProjectAwk = `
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
  type = jstr($0, "type")
  if (type == "text" && index($0, "\"text\":\"")) {
    print jstr($0, "text"); fflush()
  } else if (type == "error") {
    msg = jstr($0, "message")
    if (msg == "") msg = $0
    print "opencode error: " msg; fflush()
  }
}
`

func taskRunnerScript(agent AgentType, id, workdir string, req TaskRequest) (string, error) {
	spec := agentSpecFor(agent)
	if req.AutoContinue != nil {
		return taskAutoContinueRunnerScript(agent, id, workdir, req, spec)
	}
	cli, err := taskCommand(spec, req.sessionID, continuingRequest(req))
	if err != nil {
		return "", err
	}
	if agent == AgentOpenCode && req.OpenCodeTitle != "" {
		at := len(cli) - 2
		cli = append(cli, "", "")
		copy(cli[at+2:], cli[at:len(cli)-2])
		cli[at], cli[at+1] = "--title", req.OpenCodeTitle
	}
	var b strings.Builder
	b.WriteString("#!/bin/sh\nexport LANG=C.UTF-8\nexport LC_ALL=C.UTF-8\n")
	if req.Kind == "chat" {
		b.WriteString("export AGENTHIVE_TASK_ID=" + shellQuote(id) + " CHAT_RUN=1 CHAT_SESSION_ID=" + shellQuote(req.sessionID) + "\n")
	}
	b.WriteString("TASK_DIR=" + shellQuote(taskPrivateDir(id)) + "\nexport TASK_DIR AGENTHIVE_HANDOFF_FILE=" + shellQuote(taskHandoffPath(id)) + " AGENTHIVE_HANDOFF_MAX_BYTES=" + fmt.Sprint(firstNonZero(req.handoffMaxBytes, DefaultTaskHandoffMaxBytes)) + "\nWORKDIR=" + shellQuote(workdir) + "\n")
	b.WriteString(taskRunEndSupport(id))
	if req.Kind == "chat" {
		b.WriteString("finish() { rc=$1; if [ \"$rc\" -eq 0 ] && [ ! -s \"$TASK_DIR/session.id\" ] && [ -n \"$CHAT_SESSION_ID\" ]; then printf '%s\\n' \"$CHAT_SESSION_ID\" > \"$TASK_DIR/session.id\"; fi; printf '%s\\n' \"$rc\" > \"$TASK_DIR/exit.tmp\"; mv \"$TASK_DIR/exit.tmp\" \"$TASK_DIR/exit.code\"; report_run_ended; exit \"$rc\"; }\n")
	} else {
		b.WriteString("finish() { rc=$1; printf '%s\\n' \"$rc\" > \"$TASK_DIR/exit.tmp\"; mv \"$TASK_DIR/exit.tmp\" \"$TASK_DIR/exit.code\"; report_run_ended; exit \"$rc\"; }\n")
	}
	b.WriteString("mkdir -p \"$WORKDIR\" || finish 125\ncd \"$WORKDIR\" || finish 125\n")
	for _, repo := range req.Repos {
		name := repoDirectory(repo.URL)
		if name == "" {
			return "", fmt.Errorf("repository URL has no directory name")
		}
		args := []string{"git", "clone"}
		if repo.Ref != "" {
			args = append(args, "--branch", repo.Ref)
		}
		args = append(args, "--", repo.URL, path.Join(workdir, name))
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = shellQuote(a)
		}
		b.WriteString(strings.Join(parts, " ") + " || { echo 'repository clone failed'; finish 125; }\n")
	}
	b.WriteString("AGENTHIVE_INSTRUCTIONS=$(cat \"$TASK_DIR/instructions\")\nexport AGENTHIVE_INSTRUCTIONS\n")
	b.WriteString("if [ ! -s \"$TASK_DIR/instructions\" ]; then echo 'task setup: instructions file is empty'; finish 125; fi\n")
	if spec.Task.Session != nil {
		sessionID := req.sessionID
		if sessionID != "" && (req.Kind != "chat" || req.ContinueSession) {
			b.WriteString("printf '%s\\n' " + shellQuote(sessionID) + " > \"$TASK_DIR/session.id\"\n")
		}
		if spec.Task.Session.FromOutput != "" && !continuingRequest(req) {
			writeTaskCLIStart(&b, req.TimeoutSeconds, taskCommandShell(cli))
			// The definition's regex (an extended regex with one capture
			// group, validated with the definition) is used as is with sed -E;
			// "/" and the shell quote are escaped for the s/// command.
			pattern := strings.ReplaceAll(spec.Task.Session.FromOutput, "/", `\/`)
			pattern = strings.ReplaceAll(pattern, "'", `'\''`)
			b.WriteString("wait \"$cli_pid\"; rc=$?; wait \"$watcher_pid\"; [ ! -f \"$TASK_DIR/ended-by\" ] || rc=0; sed -n -E 's/.*" + pattern + ".*/\\1/p' \"$TASK_DIR/out.log\" | head -n 1 > \"$TASK_DIR/session.id\"\nfinish \"$rc\"\n")
			return b.String(), nil
		}
		if spec.Task.Output == "adapter" {
			// Stream opencode's JSON events through the projector so the
			// live log shows readable text as it arrives (not after the
			// CLI exits), and preserve the CLI's exit code (a pipeline
			// would report the projector's).
			adapter, ok := adapterFor(spec.Adapter).(taskOutputAdapter)
			if !ok {
				return "", fmt.Errorf("agent definition %q requests adapter task output without a task output adapter", agent)
			}
			b.WriteString("# CLI command: " + taskCommandShell(cli) + "\n")
			b.WriteString("{ setsid sh -c " + shellQuote("printf '%s\\n' \"$$\" > \"$TASK_DIR/cli.pgid\"; timeout -k 10s "+fmt.Sprintf("%ds", req.TimeoutSeconds)+" "+taskCommandShell(cli)+" 2>&1; rc=$?; echo \"$rc\" > \"$TASK_DIR/cli.rc\"; : > \"$TASK_DIR/cli.done\"; exit \"$rc\"") + " ; } | " + adapter.TaskOutputCommand("\"$TASK_DIR/session.id\"") + " & adapter_pid=$!\n")
			b.WriteString(taskWaitForCLISession)
			writeTaskWatcherStart(&b, req.TimeoutSeconds)
			b.WriteString("wait \"$adapter_pid\"; wait \"$watcher_pid\"; rc=$(cat \"$TASK_DIR/cli.rc\" 2>/dev/null); [ ! -f \"$TASK_DIR/ended-by\" ] || rc=0; finish \"${rc:-1}\"\n")
			return b.String(), nil
		}
	}
	writeTaskCLIStart(&b, req.TimeoutSeconds, taskCommandShell(cli))
	b.WriteString("wait \"$cli_pid\"; rc=$?; wait \"$watcher_pid\"; [ ! -f \"$TASK_DIR/ended-by\" ] || rc=0; finish \"$rc\"\n")
	return b.String(), nil
}

func taskRunEndSupport(id string) string {
	return "AH_BIN=''; if [ -x /opt/agenthive/cli/ah ]; then AH_BIN=/opt/agenthive/cli/ah; else AH_BIN=$(command -v ah 2>/dev/null || :); fi\n" +
		"if [ -n \"$AH_BIN\" ] && timeout -k 1s 2s \"$AH_BIN\" run ended --check >/dev/null 2>&1; then : > \"$TASK_DIR/run-ended-supported\"; fi\n" +
		"report_run_ended() { [ ! -f \"$TASK_DIR/run-ended-supported\" ] || timeout -k 1s 14s \"$AH_BIN\" run ended " + shellQuote(id) + " >/dev/null 2>&1 || :; }\n"
}

const autoContinueSessionMarker = "__AGENTHIVE_AUTO_SESSION_ID__"

func taskAutoContinueRunnerScript(agent AgentType, id, workdir string, req TaskRequest, spec *v1alpha1.AgentDefinitionSpec) (string, error) {
	if spec == nil || spec.Task == nil || spec.Task.Session == nil || spec.Task.Session.ResumeArgs == nil {
		return "", fmt.Errorf("agent definition does not support task continuation")
	}
	if spec.Task.Output == "adapter" {
		if _, ok := adapterFor(spec.Adapter).(taskOutputAdapter); !ok {
			return "", fmt.Errorf("agent definition %q requests adapter task output without a task output adapter", agent)
		}
	}
	first, err := taskCommand(spec, req.sessionID, continuingRequest(req))
	if err != nil {
		return "", err
	}
	resume, err := taskCommand(spec, autoContinueSessionMarker, true)
	if err != nil {
		return "", err
	}
	if agent == AgentOpenCode && req.OpenCodeTitle != "" {
		first = addOpenCodeTaskTitle(first, req.OpenCodeTitle)
		resume = addOpenCodeTaskTitle(resume, req.OpenCodeTitle)
	}
	var b strings.Builder
	b.WriteString("#!/bin/sh\nexport LANG=C.UTF-8\nexport LC_ALL=C.UTF-8\n")
	b.WriteString("TASK_DIR=" + shellQuote(taskPrivateDir(id)) + "\nexport TASK_DIR AGENTHIVE_HANDOFF_FILE=" + shellQuote(taskHandoffPath(id)) + " AGENTHIVE_HANDOFF_MAX_BYTES=" + fmt.Sprint(firstNonZero(req.handoffMaxBytes, DefaultTaskHandoffMaxBytes)) + "\nWORKDIR=" + shellQuote(workdir) + "\n")
	b.WriteString(taskRunEndSupport(id))
	b.WriteString("finish() { rc=$1; reason=$2; printf '%s\\n' \"$round\" > \"$TASK_DIR/autoContinue.round\"; printf '%s\\n' \"$reason\" > \"$TASK_DIR/autoContinue.stopReason\"; printf '%s\\n' \"$rc\" > \"$TASK_DIR/exit.tmp\"; mv \"$TASK_DIR/exit.tmp\" \"$TASK_DIR/exit.code\"; report_run_ended; exit \"$rc\"; }\n")
	b.WriteString("mkdir -p \"$WORKDIR\" || { round=1; finish 125 failed; }\ncd \"$WORKDIR\" || { round=1; finish 125 failed; }\n")
	for _, repo := range req.Repos {
		name := repoDirectory(repo.URL)
		if name == "" {
			return "", fmt.Errorf("repository URL has no directory name")
		}
		args := []string{"git", "clone"}
		if repo.Ref != "" {
			args = append(args, "--branch", repo.Ref)
		}
		args = append(args, "--", repo.URL, path.Join(workdir, name))
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = shellQuote(a)
		}
		b.WriteString(strings.Join(parts, " ") + " || { echo 'repository clone failed'; round=1; finish 125 failed; }\n")
	}
	b.WriteString("round=1; max_rounds=" + strconv.Itoa(req.AutoContinue.MaxRounds) + "\nAGENTHIVE_INSTRUCTIONS=$(cat \"$TASK_DIR/instructions\")\nexport AGENTHIVE_INSTRUCTIONS\n")
	b.WriteString("if [ ! -s \"$TASK_DIR/instructions\" ]; then echo 'task setup: instructions file is empty'; finish 125 failed; fi\n")
	b.WriteString(taskAutoContinueFingerprintScript)
	if req.sessionID != "" {
		b.WriteString("printf '%s\\n' " + shellQuote(req.sessionID) + " > \"$TASK_DIR/session.id\"\n")
	}
	b.WriteString("no_changes=0\nwhile [ \"$round\" -le \"$max_rounds\" ]; do\n  printf '%s\\n' \"$round\" > \"$TASK_DIR/autoContinue.round\"\n  if [ \"$round\" -gt 1 ]; then report_run_ended & fi\n  before=$(task_fingerprint 2>/dev/null); before_ok=$?\n  rm -f \"$TASK_DIR/cli.pgid\" \"$TASK_DIR/cli.rc\" \"$TASK_DIR/cli.done\" \"$TASK_DIR/ended-by\"\n  if [ \"$round\" -gt 1 ]; then AGENTHIVE_INSTRUCTIONS=$(cat \"$TASK_DIR/continue-instructions\"); export AGENTHIVE_INSTRUCTIONS; printf '%s\\n' \"--- round $round of $max_rounds ---\"; session_id=$(cat \"$TASK_DIR/session.id\" 2>/dev/null); case \"$session_id\" in ''|*[!A-Za-z0-9._-]*) finish 0 no-session;; esac; [ \"${#session_id}\" -le 128 ] || finish 0 no-session; export session_id;\n")
	writeAutoTaskRound(&b, spec, resume, req.TimeoutSeconds)
	b.WriteString("  else\n")
	writeAutoTaskRound(&b, spec, first, req.TimeoutSeconds)
	b.WriteString("  fi\n  [ \"$rc\" -eq 0 ] || finish \"$rc\" failed\n  [ ! -f \"$AGENTHIVE_HANDOFF_FILE\" ] || finish 0 handoff\n  [ \"$round\" -lt \"$max_rounds\" ] || finish 0 max-rounds\n  after=$(task_fingerprint 2>/dev/null); after_ok=$?\n  if [ \"$before_ok\" -eq 0 ] && [ \"$after_ok\" -eq 0 ] && [ \"$before\" = \"$after\" ]; then no_changes=$((no_changes + 1)); else no_changes=0; fi\n  [ \"$no_changes\" -lt 3 ] || finish 0 no-changes\n  session_id=$(cat \"$TASK_DIR/session.id\" 2>/dev/null); case \"$session_id\" in ''|*[!A-Za-z0-9._-]*) finish 0 no-session;; esac; [ \"${#session_id}\" -le 128 ] || finish 0 no-session\n  round=$((round + 1))\ndone\n")
	return b.String(), nil
}

const taskAutoContinueFingerprintScript = `task_fingerprint() {
  timeout 30s sh -c '
    cd "$1" || exit 2
    command -v git >/dev/null 2>&1 || exit 2
    root=$(git rev-parse --show-toplevel) || exit 2
    cd "$root" || exit 2
    GIT_OPTIONAL_LOCKS=0
    export GIT_OPTIONAL_LOCKS
    git rev-parse HEAD || exit 2
    git -c core.quotePath=false diff --binary HEAD -- . ":(exclude).agenthive/**" | cksum || exit 2
    git -c core.quotePath=false ls-files --others --exclude-standard | while IFS= read -r file; do
      case "$file" in .agenthive|.agenthive/*) continue;; esac
      printf "%s " "$file"
      cksum < "$file" || exit 2
    done
  ' task-fingerprint "$WORKDIR"
}
`

func writeAutoTaskRound(b *strings.Builder, spec *v1alpha1.AgentDefinitionSpec, cli []string, timeoutSeconds int) {
	command := taskCommandShell(cli)
	if spec.Task.Output == "adapter" {
		adapter, ok := adapterFor(spec.Adapter).(taskOutputAdapter)
		if !ok {
			b.WriteString("  rc=125\n")
			return
		}
		wrapped := "printf '%s\\n' \"$$\" > \"$TASK_DIR/cli.pgid\"; timeout -k 10s " + fmt.Sprintf("%ds", timeoutSeconds) + " " + command + " 2>&1; rc=$?; echo \"$rc\" > \"$TASK_DIR/cli.rc\"; : > \"$TASK_DIR/cli.done\"; exit \"$rc\""
		b.WriteString("  { setsid sh -c " + shellQuote(wrapped) + " ; } | " + adapter.TaskOutputCommand("\"$TASK_DIR/session.id\"") + " & adapter_pid=$!\n")
		b.WriteString(taskWaitForCLISession)
		writeTaskWatcherStart(b, timeoutSeconds)
		b.WriteString("  wait \"$adapter_pid\"; wait \"$watcher_pid\"; rc=$(cat \"$TASK_DIR/cli.rc\" 2>/dev/null); [ ! -f \"$TASK_DIR/ended-by\" ] || rc=0; rc=${rc:-1}\n")
	} else {
		writeTaskCLIStart(b, timeoutSeconds, command)
		b.WriteString("  wait \"$cli_pid\"; rc=$?; wait \"$watcher_pid\"; [ ! -f \"$TASK_DIR/ended-by\" ] || rc=0\n")
	}
	if spec.Task.Session.FromOutput != "" {
		pattern := strings.ReplaceAll(spec.Task.Session.FromOutput, "/", `\/`)
		pattern = strings.ReplaceAll(pattern, "'", `'\''`)
		b.WriteString("  if [ ! -s \"$TASK_DIR/session.id\" ]; then sed -n -E 's/.*" + pattern + ".*/\\1/p' \"$TASK_DIR/out.log\" | head -n 1 > \"$TASK_DIR/session.id\"; fi\n")
	}
}

func addOpenCodeTaskTitle(cli []string, title string) []string {
	at := len(cli) - 2
	cli = append(cli, "", "")
	copy(cli[at+2:], cli[at:len(cli)-2])
	cli[at], cli[at+1] = "--title", title
	return cli
}

func writeTaskCLIStart(b *strings.Builder, timeoutSeconds int, command string) {
	b.WriteString("# CLI command: " + command + "\n")
	wrapped := "printf '%s\\n' \"$$\" > \"$TASK_DIR/cli.pgid\"; timeout -k 10s " + fmt.Sprintf("%ds", timeoutSeconds) + " " + command + "; rc=$?; : > \"$TASK_DIR/cli.done\"; exit \"$rc\""
	b.WriteString("setsid sh -c " + shellQuote(wrapped) + " & cli_pid=$!\n")
	b.WriteString(taskWaitForCLISession)
	writeTaskWatcherStart(b, timeoutSeconds)
}

// taskWaitForCLISession reads the session ID the CLI's shell recorded in
// cli.pgid (its own PID: setsid made it a session and group leader) into
// cli_sid, for the handoff watcher. It gives up after 10s, or as soon as the
// CLI has already exited.
const taskWaitForCLISession = "i=0; while [ ! -s \"$TASK_DIR/cli.pgid\" ] && [ \"$i\" -lt 100 ] && [ ! -f \"$TASK_DIR/cli.done\" ]; do sleep 0.1; i=$((i + 1)); done; cli_sid=$(cat \"$TASK_DIR/cli.pgid\" 2>/dev/null || echo 0)\n"

func writeTaskWatcherStart(b *strings.Builder, timeoutSeconds int) {
	b.WriteString("deadline=$(($(date +%s) + " + strconv.Itoa(timeoutSeconds) + "))\n")
	b.WriteString("sh -c " + shellQuote(taskHandoffWatcherScript) + " watcher \"$cli_sid\" \"$AGENTHIVE_HANDOFF_FILE\" \"$AGENTHIVE_HANDOFF_MAX_BYTES\" \"$TASK_DIR/out.log\" \"${AGENTHIVE_TASK_IDLE_SECONDS:-300}\" \"$deadline\" \"$TASK_DIR/ended-by\" \"${AGENTHIVE_TASK_WATCH_POLL_SECONDS:-3}\" 10 \"$TASK_DIR/cli.done\" & watcher_pid=$!\n")
}

func repoDirectory(raw string) string {
	v := strings.TrimSuffix(strings.TrimRight(raw, "/"), ".git")
	i := strings.LastIndex(v, "/")
	if i >= 0 {
		v = v[i+1:]
	}
	if i := strings.LastIndex(v, ":"); i >= 0 {
		v = v[i+1:]
	}
	return v
}

func taskWorkdir(req TaskRequest, id string) string {
	if req.Workdir == "" {
		return "/workspace/tasks/" + id
	}
	return req.Workdir
}

func (p *Provisioner) StartTask(ctx context.Context, instanceID string, req TaskRequest) (TaskRecord, error) {
	cr, err := p.store.GetCR(ctx, instanceID)
	if err != nil {
		return TaskRecord{}, err
	}
	if cr.Spec.Mode == "task" {
		return TaskRecord{}, fmt.Errorf("%w: tasks are only supported on persistent instances", ErrTaskConflict)
	}
	spec, err := p.store.GetByID(ctx, instanceID)
	if err != nil {
		return TaskRecord{}, err
	}
	if spec.Stopped {
		return TaskRecord{}, fmt.Errorf("%w: the agent is stopped", ErrTaskConflict)
	}
	if err := validateAutoContinue(req, agentSpecFor(AgentType(cr.Spec.AgentType))); err != nil {
		return TaskRecord{}, err
	}
	if cr.Status.Phase != string(PhaseRunning) || cr.Status.WorkloadPhase != string(PhaseRunning) {
		return TaskRecord{}, fmt.Errorf("%w: agent is not Running", ErrTaskConflict)
	}
	if req.ContinueTask != "" {
		definition := agentSpecFor(AgentType(cr.Spec.AgentType))
		if definition == nil || definition.Task == nil || definition.Task.Session == nil {
			return TaskRecord{}, fmt.Errorf("%w: agent definition does not support task continuation", ErrTaskConflict)
		}
		parent, lookupErr := p.TaskRecord(ctx, instanceID, req.ContinueTask)
		if lookupErr != nil {
			return TaskRecord{}, lookupErr
		}
		req, err = continuationRequest(req, AgentType(cr.Spec.AgentType), parent)
		if err != nil {
			return TaskRecord{}, err
		}
	} else if definition := agentSpecFor(AgentType(cr.Spec.AgentType)); definition != nil && definition.Task != nil && definition.Task.Session != nil && definition.Task.Session.Generate == "uuid" {
		req.sessionID, err = newTaskSessionID()
		if err != nil {
			return TaskRecord{}, err
		}
	}
	restart := p.computeRestartState(ctx, *spec)
	if restart.RestartPending || restart.Restarting {
		return TaskRecord{}, fmt.Errorf("%w: agent is restarting", ErrTaskConflict)
	}
	if req.Workdir != "" && ((path.Clean(req.Workdir) != "/workspace" && !strings.HasPrefix(path.Clean(req.Workdir), "/workspace/")) || !path.IsAbs(req.Workdir)) {
		return TaskRecord{}, fmt.Errorf("%w: workdir must be inside /workspace", ErrTaskInvalid)
	}
	if len(req.Workdir) > 1024 {
		return TaskRecord{}, fmt.Errorf("%w: workdir must be at most 1 KiB", ErrTaskInvalid)
	}
	if len(req.Repos) > 0 {
		if spec.ToolboxDisabled {
			return TaskRecord{}, fmt.Errorf("%w: repository cloning requires the toolbox", ErrTaskInvalid)
		}
		if spec.SSHCredentialID == "" && spec.SSHCredentialName == "" {
			return TaskRecord{}, fmt.Errorf("%w: repository cloning requires an attached SSH credential", ErrTaskInvalid)
		}
		if err := validateClonePlan(req.Repos, false, firstNonEmpty(spec.SSHCredentialID, spec.SSHCredentialName)); err != nil {
			return TaskRecord{}, fmt.Errorf("%w: repos are invalid or conflict with the attached SSH credential", ErrTaskInvalid)
		}
	}
	record, err := p.store.CreateTaskRequest(ctx, instanceID, req, ActorFrom(ctx))
	if err != nil {
		return TaskRecord{}, err
	}
	if err := p.nudgeTasks(ctx, instanceID); err != nil {
		return TaskRecord{}, err
	}
	return record, nil
}

// StartChatRun queues a chat run through the same serialized task runner.
func (p *Provisioner) StartChatRun(ctx context.Context, instanceID, runID, sessionID, text string, timeoutSeconds int) (TaskRecord, error) {
	cr, err := p.store.GetCR(ctx, instanceID)
	if err != nil {
		return TaskRecord{}, err
	}
	if cr.Spec.Mode == "task" {
		return TaskRecord{}, fmt.Errorf("%w: chat runs require a persistent agent", ErrTaskConflict)
	}
	spec, err := p.store.GetByID(ctx, instanceID)
	if err != nil {
		return TaskRecord{}, err
	}
	if !spec.hasChatCapability() {
		return TaskRecord{}, fmt.Errorf("%w: the agent does not have the Chat capability", ErrTaskConflict)
	}
	if spec.Stopped {
		return TaskRecord{}, fmt.Errorf("%w: the agent is stopped", ErrTaskConflict)
	}
	if cr.Status.Phase != string(PhaseRunning) || cr.Status.WorkloadPhase != string(PhaseRunning) {
		return TaskRecord{}, fmt.Errorf("%w: agent is not Running", ErrTaskConflict)
	}
	restart := p.computeRestartState(ctx, *spec)
	if restart.RestartPending || restart.Restarting {
		return TaskRecord{}, fmt.Errorf("%w: agent is restarting", ErrTaskConflict)
	}
	definition := agentSpecFor(AgentType(cr.Spec.AgentType))
	continueSession := sessionID != ""
	if sessionID == "" && definition != nil && definition.Task != nil && definition.Task.Session != nil && definition.Task.Session.Generate == "uuid" {
		sessionID, err = newTaskSessionID()
		if err != nil {
			return TaskRecord{}, err
		}
	}
	record, err := p.store.CreateChatRunRequest(ctx, instanceID, runID, sessionID, text, timeoutSeconds, continueSession, ActorFrom(ctx))
	if err != nil {
		return TaskRecord{}, err
	}
	if err := p.nudgeTasks(ctx, instanceID); err != nil {
		return TaskRecord{}, err
	}
	return record, nil
}

func continuationRequest(req TaskRequest, agent AgentType, parent TaskRecord) (TaskRequest, error) {
	if parent.Status != "Succeeded" && parent.Status != "Failed" && parent.Status != "Cancelled" {
		return TaskRequest{}, fmt.Errorf("%w: task to continue must be terminal", ErrTaskConflict)
	}
	if parent.SessionID == "" {
		return TaskRequest{}, fmt.Errorf("%w: task has no captured session", ErrTaskConflict)
	}
	req.sessionID = parent.SessionID
	req.continuedFrom = parent.ID
	if req.Workdir == "" {
		req.Workdir = parent.Workdir
	}
	return req, nil
}

func (p *Provisioner) TaskRecords(ctx context.Context, instanceID string) ([]TaskRecord, error) {
	cr, err := p.store.GetCR(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	out := make([]TaskRecord, 0, len(cr.Status.Tasks))
	statusIDs := make(map[string]struct{}, len(cr.Status.Tasks))
	for _, r := range cr.Status.Tasks {
		if r.Kind == "chat" {
			continue
		}
		out = append(out, taskRecordFromCR(r))
		statusIDs[r.ID] = struct{}{}
	}
	requests, err := p.store.ListTaskRequests(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	queued := 0
	for _, cm := range requests {
		if cm.Labels[taskStateLabel] == "queued" || cm.Labels[taskStateLabel] == "cancel-requested" {
			queued++
		}
	}
	for _, cm := range requests {
		state := cm.Labels[taskStateLabel]
		startedRequest := state == "running" || (state == "cancel-requested" && cm.Annotations[taskPodUIDAnnotation] != "")
		if state != "queued" && state != "cancel-requested" && !startedRequest {
			continue
		}
		req, e := decodeTaskRequest(cm)
		if e != nil {
			continue
		}
		if req.Request.Kind == "chat" {
			continue
		}
		if startedRequest {
			if _, ok := statusIDs[req.ID]; ok {
				continue
			}
			rec := TaskRecord{ID: req.ID, Kind: req.Request.Kind, Status: "Running", CreatedAt: &req.CreatedAt, RequestedBy: req.RequestedBy, Preview: taskPreview(req.Request), Workdir: taskWorkdir(req.Request, req.ID), TimeoutSeconds: req.Request.TimeoutSeconds, QueuedCount: queued, PodUID: cm.Annotations[taskPodUIDAnnotation], SessionID: req.SessionID, ContinuedFrom: req.ContinuedFrom, Handoff: taskHandoffSummary(req.Request), AutoContinue: initialAutoContinueStatus(req.Request)}
			if started := cm.Annotations[taskStartedAnnotation]; started != "" {
				if parsed, parseErr := time.Parse(time.RFC3339Nano, started); parseErr == nil {
					rec.StartedAt = &parsed
				}
			}
			out = append(out, rec)
			continue
		}
		rec := TaskRecord{ID: req.ID, Status: "Queued", CreatedAt: &req.CreatedAt, RequestedBy: req.RequestedBy, Preview: truncate(strings.TrimSpace(req.Request.Instructions), 2048), Workdir: taskWorkdir(req.Request, req.ID), TimeoutSeconds: req.Request.TimeoutSeconds, ContinuedFrom: req.ContinuedFrom, QueuedCount: queued, Handoff: taskHandoffSummary(req.Request), AutoContinue: initialAutoContinueStatus(req.Request)}
		for _, existing := range out {
			if existing.ID == rec.ID {
				rec.Status = existing.Status
				rec.StartedAt = existing.StartedAt
			}
		}
		out = append(out, rec)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt == nil {
			return false
		}
		if out[j].CreatedAt == nil {
			return true
		}
		return out[i].CreatedAt.After(*out[j].CreatedAt)
	})
	if len(out) > maxTaskHistory {
		out = out[:maxTaskHistory]
	}
	return out, nil
}

func (p *Provisioner) TaskRecord(ctx context.Context, instanceID, taskID string) (TaskRecord, error) {
	records, err := p.TaskRecords(ctx, instanceID)
	if err != nil {
		return TaskRecord{}, err
	}
	for _, r := range records {
		if r.ID == taskID {
			return r, nil
		}
	}
	return TaskRecord{}, ErrTaskNotFound
}

func (p *Provisioner) TaskHandoff(ctx context.Context, instanceID, taskID string) (TaskHandoff, error) {
	if !validTaskID(taskID) {
		return TaskHandoff{}, ErrTaskNotFound
	}
	rec, err := p.TaskRecord(ctx, instanceID, taskID)
	if err != nil {
		return TaskHandoff{}, err
	}
	return p.store.TaskHandoff(ctx, instanceID, taskID, rec.Handoff)
}

func (p *Provisioner) TaskOutput(ctx context.Context, instanceID, taskID string) (string, error) {
	return p.store.TaskOutput(ctx, instanceID, taskID)
}

func (p *Provisioner) CancelTask(ctx context.Context, instanceID, taskID string) (bool, error) {
	release, err := p.lockAgentTaskState(ctx, instanceID)
	if err != nil {
		return false, err
	}
	defer release()
	r, err := p.TaskRecord(ctx, instanceID, taskID)
	if err != nil {
		return false, err
	}
	if r.Status != "Queued" && r.Status != "Running" {
		return false, p.store.DeleteTask(ctx, instanceID, taskID)
	}
	cm, err := p.k8s.CoreV1().ConfigMaps(p.store.namespace).Get(ctx, taskRequestName(instanceID, taskID), metav1.GetOptions{})
	if err != nil {
		return false, err
	}
	if cm.Labels == nil {
		cm.Labels = map[string]string{}
	}
	cm.Labels[taskStateLabel] = "cancel-requested"
	if cm.Annotations == nil {
		cm.Annotations = map[string]string{}
	}
	cm.Annotations[taskCancelActorAnnotation] = ActorFrom(ctx)
	_, err = p.k8s.CoreV1().ConfigMaps(p.store.namespace).Update(ctx, cm, metav1.UpdateOptions{})
	if err == nil {
		err = p.nudgeTasks(ctx, instanceID)
	}
	return true, err
}

const taskNudgeAnnotation = "agenthive.io/task-nudge"

func (p *Provisioner) nudgeTasks(ctx context.Context, id string) error {
	cr, err := p.store.GetCR(ctx, id)
	if err != nil {
		return err
	}
	patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]string{taskNudgeAnnotation: fmt.Sprint(time.Now().UnixNano())}}})
	_, err = p.store.crs().Patch(ctx, cr.Name, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// NudgeTaskCheck requests an early task monitor pass for one agent.
func (p *Provisioner) NudgeTaskCheck(ctx context.Context, id string) error {
	return p.nudgeTasks(ctx, id)
}

func (p *Provisioner) TaskLiveLog(ctx context.Context, target ShellTarget, taskID string, follow bool) (io.ReadCloser, error) {
	if !validTaskID(taskID) {
		return nil, ErrTaskNotFound
	}
	logPath := taskOutputPath(taskID)
	args := []string{"tail", "-c", fmt.Sprint(maxTaskOutputBytes), logPath}
	if follow {
		markerBytes := make([]byte, 8)
		if _, err := rand.Read(markerBytes); err != nil {
			return nil, fmt.Errorf("creating task follow marker: %w", err)
		}
		marker := hex.EncodeToString(markerBytes)
		args = []string{"sh", "-c", taskFollowScript(taskID, marker), "follow-" + marker}
		stream, err := p.execPipedStdout(ctx, target.Namespace, target.PodName, target.ContainerName, args)
		if err != nil {
			return nil, err
		}
		return &taskFollowReadCloser{ReadCloser: stream, ctx: ctx, cleanup: func() {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			pidfile := taskPrivateDir(taskID) + "/follow." + marker + ".pid"
			_, _ = p.taskExec().Run(cleanupCtx, target, []string{"sh", "-c", taskFollowCleanupScript(), "cleanup", pidfile, marker}, nil)
		}}, nil
	}
	return p.execPipedStdout(ctx, target.Namespace, target.PodName, target.ContainerName, args)
}

type taskFollowReadCloser struct {
	io.ReadCloser
	ctx     context.Context
	cleanup func()
}

func (r *taskFollowReadCloser) Close() error {
	err := r.ReadCloser.Close()
	if r.ctx.Err() != nil {
		r.cleanup()
	}
	return err
}

func (p *Provisioner) runTask(ctx context.Context, instanceID string, target ShellTarget, agent AgentType, req storedTaskRequest, podUID string) (TaskRecord, error) {
	workdir := taskWorkdir(req.Request, req.ID)
	// The path check is performed in the pod after creating the requested
	// directory, so symlinks cannot escape /workspace.
	check := []string{"sh", "-c", "mkdir -p -- \"$1\" && realpath \"$1\"", "sh", workdir}
	resolved, err := p.runTaskExec(ctx, taskExecCheckTimeout, target, check, nil)
	if err != nil {
		return TaskRecord{}, fmt.Errorf("resolving task workdir: %w", err)
	}
	resolved = strings.TrimSpace(resolved)
	if resolved != "/workspace" && !strings.HasPrefix(resolved, "/workspace/") {
		return TaskRecord{}, fmt.Errorf("workdir must resolve inside /workspace")
	}
	private := taskPrivateDir(req.ID)
	if _, err = p.runTaskExec(ctx, taskExecCheckTimeout, target, []string{"sh", "-c", "mkdir -p -- \"$1\"", "sh", private}, nil); err != nil {
		return TaskRecord{}, err
	}
	if _, err = p.runTaskExec(ctx, taskExecCheckTimeout, target, []string{"sh", "-c", taskPruneScript, "sh", "/workspace/.agenthive/tasks", req.ID, fmt.Sprint(maxTaskHistory), fmt.Sprint(req.Request.TimeoutSeconds)}, nil); err != nil {
		log.Printf("prune old task folders for %s: %v", instanceID, err)
	}
	runnerRequest := req.Request
	if p.agentSettings != nil {
		if max, e := p.agentSettings.GetTaskHandoffMaxBytes(ctx); e == nil {
			runnerRequest.handoffMaxBytes = max
		}
	}
	if p.store != nil {
		if err := p.store.SetTaskHandoffLimit(ctx, instanceID, req.ID, firstNonZero(runnerRequest.handoffMaxBytes, DefaultTaskHandoffMaxBytes)); err != nil {
			return TaskRecord{}, err
		}
	}
	if err = p.writeTaskFile(ctx, target, private, "instructions", []byte(req.Request.Instructions+taskHandoffInstruction(req.Request, firstNonZero(runnerRequest.handoffMaxBytes, DefaultTaskHandoffMaxBytes), req.ID))); err != nil {
		return TaskRecord{}, err
	}
	if req.Request.AutoContinue != nil {
		prompt := taskAutoContinueInstruction(req.Request, firstNonZero(runnerRequest.handoffMaxBytes, DefaultTaskHandoffMaxBytes), req.ID)
		if err = p.writeTaskFile(ctx, target, private, "continue-instructions", []byte(prompt)); err != nil {
			return TaskRecord{}, err
		}
	}
	runnerRequest.sessionID = req.SessionID
	runnerRequest.continuedFrom = req.ContinuedFrom
	script, err := taskRunnerScript(agent, req.ID, resolved, runnerRequest)
	if err != nil {
		return TaskRecord{}, err
	}
	if err = p.writeTaskFile(ctx, target, private, "runner.sh", []byte(script)); err != nil {
		return TaskRecord{}, err
	}
	launch := "cd \"$1\" || exit; nohup setsid sh \"$1/runner.sh\" > out.log 2>&1 </dev/null & pid=$!; printf '%s\\n' \"$pid\" > \"$1/pid\"; printf '%s\\n' \"$pid\""
	if _, err = p.runTaskExec(ctx, taskExecStartTimeout, target, []string{"sh", "-c", launch, "sh", private}, nil); err != nil {
		return TaskRecord{}, err
	}
	now := time.Now().UTC()
	return TaskRecord{ID: req.ID, Kind: req.Request.Kind, Status: "Running", CreatedAt: &req.CreatedAt, StartedAt: &now, RequestedBy: req.RequestedBy, Preview: taskPreview(req.Request), Workdir: resolved, TimeoutSeconds: req.Request.TimeoutSeconds, PodUID: podUID, SessionID: req.SessionID, ContinuedFrom: req.ContinuedFrom, Handoff: taskHandoffSummary(req.Request), AutoContinue: initialAutoContinueStatus(req.Request)}, nil
}

func (p *Provisioner) writeTaskFile(ctx context.Context, target ShellTarget, dir, name string, contents []byte) error {
	// The private task directory is chmod 700 before every write: it holds
	// the prompt, which may be sensitive (this was done by the old inline
	// write and must not be lost).
	command := []string{"sh", "-c", "chmod 700 \"$1\" && umask 077 && cat > \"$1/\"\"$2\"; got=$(wc -c < \"$1/\"\"$2\" | tr -d ' '); printf '%s' \"$got\"", "sh", dir, name}
	for attempt := 0; attempt < 2; attempt++ {
		gotText, err := p.runTaskExec(ctx, taskExecStartTimeout, target, command, strings.NewReader(string(contents)))
		if err != nil {
			return err
		}
		got, parseErr := strconv.Atoi(strings.TrimSpace(gotText))
		if parseErr == nil && got == len(contents) {
			if name == "runner.sh" {
				_, err = p.runTaskExec(ctx, taskExecStartTimeout, target, []string{"chmod", "700", path.Join(dir, name)}, nil)
			}
			return err
		}
		if attempt == 1 {
			return fmt.Errorf("task setup: %s transfer incomplete (got %s of %d bytes)", name, strings.TrimSpace(gotText), len(contents))
		}
	}
	return nil
}

// taskTransitionRequeue is how soon the controller looks at an agent's
// tasks again after one changed state.
const taskTransitionRequeue = time.Second

// reconcileTasks drives an agent's task queue. The controller ignores its
// own status writes (workChanged), so when a step finishes, cancels or
// fails a task it must ask to run again itself: otherwise the next queued
// task waits until some unrelated event wakes the controller.
func (r *instanceReconciler) reconcileTasks(ctx context.Context, cr *v1alpha1.AgentInstance) (bool, reconcile.Result, error) {
	handled, res, err := r.reconcileTasksStep(ctx, cr)
	return handled, requeueAfterTaskTransition(handled, res, err), err
}

// requeueAfterTaskTransition turns "handled, but no requeue asked for"
// (a task just changed state) into a short requeue.
func requeueAfterTaskTransition(handled bool, res reconcile.Result, err error) reconcile.Result {
	if handled && err == nil && res.IsZero() {
		return reconcile.Result{RequeueAfter: taskTransitionRequeue}
	}
	return res
}

func (r *instanceReconciler) reconcileTasksStep(ctx context.Context, cr *v1alpha1.AgentInstance) (bool, reconcile.Result, error) {
	p := r.p
	if cr.Spec.Mode == "task" || cr.Status.Provisioning || cr.DeletionTimestamp != nil {
		return false, reconcile.Result{}, nil
	}
	requests, err := p.store.ListTaskRequests(ctx, cr.Spec.ID)
	if err != nil {
		return true, reconcile.Result{}, err
	}
	var active *TaskRecord
	for i := range cr.Status.Tasks {
		if cr.Status.Tasks[i].Status == "Running" {
			v := taskRecordFromCR(cr.Status.Tasks[i])
			active = &v
			break
		}
	}
	// A cancel request for a task that never started needs nothing from the
	// agent, so settle it now even while another task runs. Otherwise a
	// cancelled queued task stays "Queued" until the running one finishes.
	activeID := ""
	if active != nil {
		activeID = active.ID
	}
	if cms := unstartedCancelRequests(requests, activeID); len(cms) > 0 {
		req, derr := decodeTaskRequest(cms[0])
		if derr == nil {
			now := time.Now().UTC()
			rec := TaskRecord{ID: req.ID, Kind: req.Request.Kind, Status: "Cancelled", CreatedAt: &req.CreatedAt, CompletedAt: &now, RequestedBy: req.RequestedBy, Preview: taskPreview(req.Request), Workdir: req.Request.Workdir, TimeoutSeconds: req.Request.TimeoutSeconds, AutoContinue: autoContinueStatusWithReason(req.Request, "cancelled")}
			rec.Reason = "cancelled while queued by " + firstNonEmpty(cms[0].Annotations[taskCancelActorAnnotation], "requester")
			if req.Request.Kind == "chat" {
				return true, reconcile.Result{}, p.finishQueuedChatRun(ctx, cr.Spec.ID, req, rec.Reason)
			}
			return true, reconcile.Result{}, p.store.SaveTaskRecord(ctx, cr.Spec.ID, rec, "")
		}
	}
	if active != nil {
		var queuedConfigs []*corev1.ConfigMap
		for _, cm := range requests {
			if cm.Labels[taskStateLabel] == "queued" {
				queuedConfigs = append(queuedConfigs, cm)
			}
		}
		if len(queuedConfigs) > maxQueuedTasks {
			overflow := queuedConfigs[len(queuedConfigs)-1]
			bad, e := decodeTaskRequest(overflow)
			if e == nil {
				now := time.Now().UTC()
				rec := TaskRecord{ID: bad.ID, Status: "Failed", CreatedAt: &bad.CreatedAt, CompletedAt: &now, RequestedBy: bad.RequestedBy, Preview: truncate(strings.TrimSpace(bad.Request.Instructions), 2048), Workdir: bad.Request.Workdir, TimeoutSeconds: bad.Request.TimeoutSeconds, Reason: "queue full", AutoContinue: autoContinueStatusWithReason(bad.Request, "failed")}
				return true, reconcile.Result{}, p.store.SaveTaskRecord(ctx, cr.Spec.ID, rec, "")
			}
		}
		if active.QueuedCount != len(queuedConfigs) {
			active.QueuedCount = len(queuedConfigs)
			if err := p.store.UpdateStatus(ctx, cr.Spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
				for i := range st.Tasks {
					if st.Tasks[i].ID == active.ID {
						st.Tasks[i].QueuedCount = active.QueuedCount
						break
					}
				}
				setActiveTaskSummary(st)
			}); err != nil {
				return true, reconcile.Result{}, err
			}
		}
		var request *corev1.ConfigMap
		for _, cm := range requests {
			if cm.Labels[taskIDLabel] == active.ID {
				request = cm
				break
			}
		}
		if request == nil {
			target, e := p.ResolveShellTargetByID(ctx, cr.Spec.ID)
			if e != nil {
				return true, reconcile.Result{RequeueAfter: taskPollInterval}, nil
			}
			return true, reconcile.Result{}, p.finishTask(ctx, cr.Spec.ID, *active, "Failed", "task process disappeared", target)
		}
		target, terr := p.ResolveShellTargetByID(ctx, cr.Spec.ID)
		if terr != nil {
			spec := crToSpec(cr)
			pod, podErr := p.k8s.CoreV1().Pods(spec.Namespace).Get(ctx, spec.podName(), metav1.GetOptions{})
			if apierrors.IsNotFound(podErr) {
				return true, reconcile.Result{RequeueAfter: taskPollInterval}, nil
			}
			if podErr == nil && (pod.Status.Phase != corev1.PodRunning || !podReady(pod)) {
				return true, reconcile.Result{RequeueAfter: taskPollInterval}, nil
			}
			if podErr == nil && string(pod.UID) != active.PodUID {
				return true, reconcile.Result{}, p.finishTask(ctx, cr.Spec.ID, *active, "Failed", "the agent restarted during the task", ShellTarget{Namespace: spec.Namespace, PodName: pod.Name, ContainerName: "agent"})
			}
			return true, reconcile.Result{RequeueAfter: taskPollInterval}, nil
		}
		if request.Labels[taskStateLabel] == "cancel-requested" {
			_, _ = p.runTaskExec(ctx, taskExecCheckTimeout, target, []string{"sh", "-c", taskCancelScript(), "sh", taskPrivateDir(active.ID)}, nil)
			active.Status = "Cancelled"
			if active.AutoContinue != nil {
				active.AutoContinue.StopReason = "cancelled"
			}
			now := time.Now().UTC()
			active.CompletedAt = &now
			active.Reason = truncate("cancelled by "+firstNonEmpty(request.Annotations[taskCancelActorAnnotation], "requester"), 1024)
			output, _ := p.runTaskExec(ctx, taskExecCheckTimeout, target, []string{"tail", "-c", fmt.Sprint(maxTaskOutputBytes), taskOutputPath(active.ID)}, nil)
			return true, reconcile.Result{}, p.store.SaveTaskRecord(ctx, cr.Spec.ID, *active, output)
		}
		pod, terr := p.k8s.CoreV1().Pods(target.Namespace).Get(ctx, target.PodName, metav1.GetOptions{})
		if terr != nil {
			return true, reconcile.Result{RequeueAfter: taskPollInterval}, nil
		}
		if string(pod.UID) != active.PodUID {
			return true, reconcile.Result{}, p.finishTask(ctx, cr.Spec.ID, *active, "Failed", "the agent restarted during the task", target)
		}
		monitor := taskMonitorScript(active.ID)
		state, terr := p.runTaskExec(ctx, taskExecCheckTimeout, target, []string{"sh", "-c", monitor}, nil)
		if terr != nil {
			return true, reconcile.Result{RequeueAfter: taskPollInterval}, nil
		}
		stateLines := strings.Split(strings.TrimSpace(state), "\n")
		fields := strings.Fields(stateLines[0])
		if len(stateLines) > 1 {
			autoFields := strings.Fields(stateLines[1])
			if len(autoFields) >= 2 && autoFields[0] == "AUTO" {
				if round, parseErr := strconv.Atoi(autoFields[1]); parseErr == nil && round > 0 {
					if active.AutoContinue == nil {
						active.AutoContinue = &TaskAutoContinueStatus{}
					}
					changed := active.AutoContinue.Round != round
					active.AutoContinue.Round = round
					if len(autoFields) > 2 && active.AutoContinue.StopReason != autoFields[2] {
						active.AutoContinue.StopReason = autoFields[2]
						changed = true
					}
					if changed {
						if err := p.store.UpdateStatus(ctx, cr.Spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
							for i := range st.Tasks {
								if st.Tasks[i].ID == active.ID {
									st.Tasks[i].AutoContinue = autoContinueStatusToAPI(active.AutoContinue)
									break
								}
							}
						}); err != nil {
							return true, reconcile.Result{}, err
						}
					}
				}
			}
		}
		if len(fields) > 1 && fields[0] == "EXIT" {
			code, _ := strconv.Atoi(fields[1])
			status, reason := "Succeeded", ""
			if code != 0 {
				status = "Failed"
				reason = taskExitReason(code)
				if reason == "task setup failed" {
					if output, _ := p.runTaskExec(ctx, taskExecCheckTimeout, target, []string{"tail", "-c", fmt.Sprint(maxTaskOutputBytes), taskOutputPath(active.ID)}, nil); strings.Contains(output, "repository clone failed") {
						reason = "repository clone failed"
					}
				}
			}
			active.Status = status
			active.ExitCode = &code
			active.Reason = reason
			now := time.Now().UTC()
			active.CompletedAt = &now
			return true, reconcile.Result{}, p.finishTask(ctx, cr.Spec.ID, *active, status, reason, target)
		}
		if len(fields) > 3 && fields[0] == "RUN" && fields[2] == "1" && fields[3] == "1" {
			return true, reconcile.Result{RequeueAfter: taskMonitorRequeue(fields)}, nil
		}
		_, _ = p.runTaskExec(ctx, taskExecCheckTimeout, target, []string{"sh", "-c", taskCancelScript(), "sh", taskPrivateDir(active.ID)}, nil)
		return true, reconcile.Result{}, p.finishTask(ctx, cr.Spec.ID, *active, "Failed", "task process disappeared", target)
	}
	// Recover a task launched just before AgentHive restarted. The request
	// object carries the pod identity and start time written before detach.
	for _, cm := range requests {
		if cm.Labels[taskStateLabel] != "running" && !(cm.Labels[taskStateLabel] == "cancel-requested" && cm.Annotations[taskPodUIDAnnotation] != "") {
			continue
		}
		req, e := decodeTaskRequest(cm)
		if e != nil {
			continue
		}
		started, _ := time.Parse(time.RFC3339Nano, cm.Annotations[taskStartedAnnotation])
		if started.IsZero() {
			started = req.CreatedAt
		}
		rec := v1alpha1.AgentTaskRecord{ID: req.ID, Status: "Running", CreatedAt: metaTime(req.CreatedAt), StartedAt: metaTime(started), RequestedBy: req.RequestedBy, Preview: truncate(strings.TrimSpace(req.Request.Instructions), 2048), Workdir: req.Request.Workdir, TimeoutSeconds: req.Request.TimeoutSeconds, PodUID: cm.Annotations[taskPodUIDAnnotation], SessionID: req.SessionID, ContinuedFrom: req.ContinuedFrom, Handoff: &v1alpha1.AgentTaskHandoffSummary{State: string(taskHandoffSummary(req.Request).State), Outcome: string(taskHandoffSummary(req.Request).Outcome)}, AutoContinue: autoContinueStatusToAPI(initialAutoContinueStatus(req.Request))}
		if err := p.store.UpdateStatus(ctx, cr.Spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
			st.Tasks = append([]v1alpha1.AgentTaskRecord{rec}, st.Tasks...)
			setActiveTaskSummary(st)
		}); err != nil {
			return true, reconcile.Result{}, err
		}
		return true, reconcile.Result{RequeueAfter: taskPollInterval}, nil
	}
	queued := 0
	for _, cm := range requests {
		if cm.Labels[taskStateLabel] == "queued" {
			queued++
		}
	}
	for _, cm := range requests {
		state := cm.Labels[taskStateLabel]
		if state != "queued" && state != "cancel-requested" {
			continue
		}
		req, err := decodeTaskRequest(cm)
		if err != nil {
			continue
		}
		now := time.Now().UTC()
		rec := TaskRecord{ID: req.ID, Status: "Queued", CreatedAt: &req.CreatedAt, RequestedBy: req.RequestedBy, Preview: truncate(strings.TrimSpace(req.Request.Instructions), 2048), Workdir: req.Request.Workdir, TimeoutSeconds: req.Request.TimeoutSeconds, QueuedCount: queued, Handoff: taskHandoffSummary(req.Request), AutoContinue: initialAutoContinueStatus(req.Request)}
		if state == "cancel-requested" {
			rec.Status = "Cancelled"
			rec.CompletedAt = &now
			rec.Reason = "cancelled while queued by " + firstNonEmpty(cm.Annotations[taskCancelActorAnnotation], "requester")
			return true, reconcile.Result{}, p.store.SaveTaskRecord(ctx, cr.Spec.ID, rec, "")
		}
		target, err := p.ResolveShellTargetByID(ctx, cr.Spec.ID)
		if err != nil {
			return true, reconcile.Result{RequeueAfter: taskPollInterval}, nil
		}
		pod, err := p.k8s.CoreV1().Pods(target.Namespace).Get(ctx, target.PodName, metav1.GetOptions{})
		if err != nil {
			return true, reconcile.Result{RequeueAfter: taskPollInterval}, nil
		}
		startedAt := time.Now().UTC()
		if err = p.store.MarkTaskRunnerStarted(ctx, cm, string(pod.UID), startedAt); err != nil {
			return true, reconcile.Result{}, err
		}
		started, err := p.runTask(ctx, cr.Spec.ID, target, AgentType(cr.Spec.AgentType), req, string(pod.UID))
		if err != nil {
			if req.Request.Kind == "chat" {
				failure := chatapi.RunResult{Outcome: chatapi.RunFailed, Reason: "The run failed before the agent could start it.", EndedAt: time.Now().UTC()}
				if saveErr := p.store.SaveChatRunResult(ctx, cr.Spec.ID, req.ID, failure); saveErr != nil {
					return true, reconcile.Result{}, saveErr
				}
				_ = p.store.client.CoreV1().ConfigMaps(p.store.namespace).Delete(ctx, taskRequestName(cr.Spec.ID, req.ID), metav1.DeleteOptions{})
				return true, reconcile.Result{}, nil
			}
			rec.Status = "Failed"
			rec.CompletedAt = &now
			rec.Reason = truncate(err.Error(), 1024)
			return true, reconcile.Result{}, p.store.SaveTaskRecord(ctx, cr.Spec.ID, rec, "")
		}
		if err = p.store.UpdateStatus(ctx, cr.Spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
			st.Tasks = append([]v1alpha1.AgentTaskRecord{{ID: started.ID, Status: started.Status, CreatedAt: metaTimePtr(started.CreatedAt), StartedAt: metaTimePtr(started.StartedAt), RequestedBy: started.RequestedBy, Preview: started.Preview, Workdir: started.Workdir, TimeoutSeconds: started.TimeoutSeconds, PodUID: started.PodUID, QueuedCount: queued, SessionID: started.SessionID, ContinuedFrom: started.ContinuedFrom, AutoContinue: autoContinueStatusToAPI(started.AutoContinue)}}, st.Tasks...)
			setActiveTaskSummary(st)
		}); err != nil {
			return true, reconcile.Result{}, err
		}
		return true, reconcile.Result{RequeueAfter: taskPollInterval}, nil
	}
	return false, reconcile.Result{}, nil
}

func (p *Provisioner) finishTask(ctx context.Context, instanceID string, record TaskRecord, status, reason string, target ShellTarget) error {
	if status != "Cancelled" {
		p.taskReadTimedOut(instanceID, record.ID, time.Now())
	}
	if endedBy, err := p.runTaskExec(ctx, taskExecCheckTimeout, target, []string{"cat", taskPrivateDir(record.ID) + "/ended-by"}, nil); err == nil && strings.TrimSpace(endedBy) == "handoff" {
		record.EndedBy = "handoff"
	}

	limit := DefaultTaskHandoffMaxBytes
	if record.Handoff != nil && record.Handoff.State == TaskHandoffPending {
		if request, getErr := p.store.client.CoreV1().ConfigMaps(p.store.namespace).Get(ctx, taskRequestName(instanceID, record.ID), metav1.GetOptions{}); getErr == nil {
			if configured, parseErr := strconv.Atoi(request.Annotations[taskHandoffLimitAnnotation]); parseErr == nil && (configured == 8192 || configured == 16384) {
				limit = configured
			}
		}
	}
	var nonceBytes [16]byte
	if _, err := rand.Read(nonceBytes[:]); err != nil {
		return fmt.Errorf("generate task handoff marker nonce: %w", err)
	}
	nonce := hex.EncodeToString(nonceBytes[:])
	command := `cat "$4/session.id" 2>/dev/null; printf "\n\036SESSION\n"; tail -c "$1" "$2"; if [ -f "$3" ]; then size=$(wc -c < "$3" | tr -d ' '); printf "\n\036HANDOFF:%s:%s\n" "$5" "$size"; head -c "$(( $6 + 1 ))" "$3"; else printf "\n\036MISSING:%s\n" "$5"; fi`
	if record.Handoff != nil && record.Handoff.State == TaskHandoffDisabled {
		command = `cat "$4/session.id" 2>/dev/null; printf "\n\036SESSION\n"; tail -c "$1" "$2"`
	}
	args := []string{"sh", "-c", command, "sh", fmt.Sprint(maxTaskOutputBytes), taskOutputPath(record.ID), taskHandoffPath(record.ID), taskPrivateDir(record.ID), nonce, fmt.Sprint(limit)}
	output, err := p.runTaskExec(ctx, taskExecCheckTimeout, target, args, nil)
	if err != nil {
		if status != "Cancelled" && errors.Is(err, context.DeadlineExceeded) && p.taskReadTimedOut(instanceID, record.ID, time.Now()) {
			return fmt.Errorf("capturing task output and handoff: %w", err)
		}
		output = ""
	} else {
		p.clearTaskReadTimeout(instanceID, record.ID)
	}
	if i := strings.Index(output, "\n\x1eSESSION\n"); i >= 0 {
		record.SessionID = strings.TrimSpace(output[:i])
		output = output[i+len("\n\x1eSESSION\n"):]
	}
	if record.Handoff == nil {
		record.Handoff = &TaskHandoffSummary{State: TaskHandoffPending, Outcome: TaskHandoffUnspecified}
	}
	if record.Handoff.State == TaskHandoffPending {
		handoffMarker := "\n\x1eHANDOFF:" + nonce + ":"
		missingMarker := "\n\x1eMISSING:" + nonce + "\n"
		if i := strings.Index(output, handoffMarker); i >= 0 {
			framed := output[i+len(handoffMarker):]
			declaredSize, raw, found := strings.Cut(framed, "\n")
			realSize, sizeErr := strconv.Atoi(declaredSize)
			if !found || sizeErr != nil || realSize < 0 {
				return fmt.Errorf("invalid task handoff capture frame")
			}
			parsed, _ := ParseTaskHandoff([]byte(raw), limit)
			if realSize > limit {
				parsed = TaskHandoff{State: TaskHandoffInvalid, Outcome: TaskHandoffUnspecified, SizeBytes: realSize, Reason: fmt.Sprintf("handoff exceeds the %d byte limit", limit)}
			} else if parsed.SizeBytes != realSize {
				parsed = TaskHandoff{State: TaskHandoffInvalid, Outcome: TaskHandoffUnspecified, SizeBytes: realSize, Reason: "handoff changed while it was being read"}
			}
			record.Handoff = &TaskHandoffSummary{State: parsed.State, Outcome: parsed.Outcome}
			record.HandoffBody = parsed.Body
			now := time.Now().UTC()
			parsed.CapturedAt = &now
			record.HandoffDetail = &parsed
			output = output[:i]
		} else if i := strings.Index(output, missingMarker); i >= 0 {
			record.Handoff = &TaskHandoffSummary{State: TaskHandoffMissing, Outcome: TaskHandoffUnspecified}
			output = output[:i]
		} else {
			record.Handoff = &TaskHandoffSummary{State: TaskHandoffMissing, Outcome: TaskHandoffUnspecified}
		}
	}
	record.Status = status
	record.Reason = reason
	if record.AutoContinue != nil && record.AutoContinue.StopReason == "" {
		if status == "Cancelled" {
			record.AutoContinue.StopReason = "cancelled"
		} else if status == "Failed" {
			record.AutoContinue.StopReason = "failed"
		}
	}
	now := time.Now().UTC()
	record.CompletedAt = &now
	if record.Kind == "chat" {
		outcome := chatapi.RunSucceeded
		if status == "Cancelled" {
			outcome = chatapi.RunCancelled
			reason = chatRunFailureReason(status, reason, record.ExitCode)
		} else if status != "Succeeded" {
			outcome = chatapi.RunFailed
			reason = chatRunFailureReason(status, reason, record.ExitCode)
		}
		result := chatapi.RunResult{Outcome: outcome, Reason: reason, SessionID: record.SessionID, Handoff: record.HandoffBody, Output: truncateTail(output, chatapi.MaxRunOutputBytes), StartedAt: record.StartedAt, EndedAt: now}
		if err := p.store.SaveChatRunResult(ctx, instanceID, record.ID, result); err != nil {
			return err
		}
		if err := p.store.UpdateStatus(ctx, instanceID, func(st *v1alpha1.AgentInstanceStatus) {
			out := st.Tasks[:0]
			for _, entry := range st.Tasks {
				if entry.ID != record.ID {
					out = append(out, entry)
				}
			}
			st.Tasks = out
			setActiveTaskSummary(st)
		}); err != nil {
			return err
		}
		if err := p.store.client.CoreV1().ConfigMaps(p.store.namespace).Delete(ctx, taskRequestName(instanceID, record.ID), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		p.clearTaskReadTimeout(instanceID, record.ID)
		return nil
	}
	if err := p.store.SaveTaskRecord(ctx, instanceID, record, output); err != nil {
		return err
	}
	p.clearTaskReadTimeout(instanceID, record.ID)
	return nil
}

func chatRunFailureReason(status, reason string, exitCode *int) string {
	if status == "Cancelled" {
		switch {
		case strings.Contains(reason, "delet"):
			return "The agent was deleted during the run."
		case strings.Contains(reason, "updat") || strings.Contains(reason, "edit"):
			return "The agent was edited during the run."
		case strings.Contains(reason, "restart"):
			return "The agent restarted during the run."
		case strings.Contains(reason, "stopp"):
			return "The agent was stopped during the run."
		default:
			return "The run was stopped by the owner."
		}
	}
	if strings.Contains(reason, "timed out") || strings.Contains(reason, "timeout") {
		return "The run reached its time limit."
	}
	if strings.Contains(reason, "disappeared") {
		return "The agent restarted during the run."
	}
	if exitCode != nil {
		return fmt.Sprintf("The run failed with exit code %d.", *exitCode)
	}
	if strings.TrimSpace(reason) == "" {
		return "The run failed before it could return a reply."
	}
	clean := strings.TrimSpace(reason)
	if !strings.HasSuffix(clean, ".") {
		clean += "."
	}
	return clean
}

func truncateTail(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[len(s)-limit:]
}

func (p *Provisioner) finishQueuedChatRun(ctx context.Context, id string, req storedTaskRequest, reason string) error {
	result := chatapi.RunResult{Outcome: chatapi.RunCancelled, Reason: chatRunFailureReason("Cancelled", reason, nil), EndedAt: time.Now().UTC()}
	if err := p.store.SaveChatRunResult(ctx, id, req.ID, result); err != nil {
		return err
	}
	if err := p.store.client.CoreV1().ConfigMaps(p.store.namespace).Delete(ctx, taskRequestName(id, req.ID), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

func (p *Provisioner) PendingChatRunResults(ctx context.Context) ([]StoredChatRunResult, error) {
	return p.store.PendingChatRunResults(ctx)
}

func (p *Provisioner) DeleteChatRunResult(ctx context.Context, agentID, runID string) error {
	return p.store.DeleteChatRunResult(ctx, agentID, runID)
}

func (p *Provisioner) ChatRunState(ctx context.Context, agentID, runID string) (exists, started bool, err error) {
	cm, err := p.store.client.CoreV1().ConfigMaps(p.store.namespace).Get(ctx, taskRequestName(agentID, runID), metav1.GetOptions{})
	if err == nil {
		req, decodeErr := decodeTaskRequest(cm)
		if decodeErr != nil || req.ID != runID || req.Request.Kind != "chat" {
			return false, false, nil
		}
		return true, cm.Labels[taskStateLabel] == "running", nil
	}
	if !apierrors.IsNotFound(err) {
		return false, false, err
	}
	_, err = p.store.client.CoreV1().ConfigMaps(p.store.namespace).Get(ctx, chatRunResultName(agentID, runID), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, false, nil
	}
	return err == nil, false, err
}

func (p *Provisioner) CancelChatRun(ctx context.Context, agentID, runID string) error {
	cm, err := p.store.client.CoreV1().ConfigMaps(p.store.namespace).Get(ctx, taskRequestName(agentID, runID), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return ErrTaskNotFound
	}
	if err != nil {
		return err
	}
	req, err := decodeTaskRequest(cm)
	if err != nil || req.Request.Kind != "chat" {
		return ErrTaskNotFound
	}
	if cm.Labels[taskStateLabel] == "queued" {
		return p.finishQueuedChatRun(ctx, agentID, req, "stopped by owner")
	}
	if cm.Labels[taskStateLabel] != "running" {
		return ErrTaskConflict
	}
	return p.cancelActiveTask(ctx, agentID, "stopped by owner")
}

// cancelActiveTask terminates active work before an intentional workload
// replacement. Queued requests remain durable and run after the Pod is ready.
func (p *Provisioner) cancelActiveTask(ctx context.Context, id, reason string) error {
	release, err := p.lockAgentTaskState(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	return p.cancelActiveTaskUnlocked(ctx, id, reason)
}

func (p *Provisioner) cancelActiveTaskUnlocked(ctx context.Context, id, reason string) error {
	cr, err := p.store.GetCR(ctx, id)
	if err != nil {
		return err
	}
	requests, err := p.store.ListTaskRequests(ctx, id)
	if err != nil {
		return err
	}
	var target ShellTarget
	for _, cm := range requests {
		if cm.Labels[taskStateLabel] != "running" {
			continue
		}
		req, e := decodeTaskRequest(cm)
		if e != nil {
			continue
		}
		rec := TaskRecord{ID: req.ID, Kind: req.Request.Kind, Status: "Cancelled", CreatedAt: &req.CreatedAt, RequestedBy: req.RequestedBy, Preview: taskPreview(req.Request), Workdir: req.Request.Workdir, TimeoutSeconds: req.Request.TimeoutSeconds, Reason: truncate(reason, 1024), AutoContinue: autoContinueStatusWithReason(req.Request, "cancelled")}
		for _, old := range cr.Status.Tasks {
			if old.ID == req.ID {
				rec.StartedAt = timePtr(old.StartedAt)
				rec.PodUID = old.PodUID
				rec.ExitCode = old.ExitCode
				if old.AutoContinue != nil && rec.AutoContinue != nil {
					rec.AutoContinue.Round = old.AutoContinue.Round
				}
				break
			}
		}
		if cm.Labels[taskStateLabel] == "running" {
			if target.PodName == "" {
				target, e = p.ResolveShellTargetByID(ctx, id)
			}
			if e == nil {
				_, execErr := p.runTaskExec(ctx, taskExecCheckTimeout, target, []string{"sh", "-c", taskCancelScript(), "sh", taskPrivateDir(req.ID)}, nil)
				if execErr != nil {
					log.Printf("tasks: best-effort cancellation of task %s failed: %v", req.ID, execErr)
				}
				rec.Status = "Cancelled"
				now := time.Now().UTC()
				rec.CompletedAt = &now
				if pod, podErr := p.k8s.CoreV1().Pods(target.Namespace).Get(ctx, target.PodName, metav1.GetOptions{}); podErr == nil {
					rec.PodUID = string(pod.UID)
				}
			}
		}
		if target.PodName != "" {
			if err := p.finishTask(ctx, id, rec, "Cancelled", rec.Reason, target); err != nil {
				return err
			}
		} else if req.Request.Kind == "chat" {
			if err := p.finishQueuedChatRun(ctx, id, req, reason); err != nil {
				return err
			}
		} else if err := p.store.SaveTaskRecord(ctx, id, rec, ""); err != nil {
			return err
		}
	}
	// If status says Running but its request object was lost, close the
	// record as cancelled; there is no prompt to recover or replay.
	for _, entry := range cr.Status.Tasks {
		if entry.Status != "Running" {
			continue
		}
		found := false
		for _, cm := range requests {
			if cm.Labels[taskIDLabel] == entry.ID {
				found = true
				break
			}
		}
		if !found {
			rec := taskRecordFromCR(entry)
			rec.Status = "Cancelled"
			now := time.Now().UTC()
			rec.CompletedAt = &now
			rec.Reason = truncate(reason, 1024)
			if err := p.store.SaveTaskRecord(ctx, id, rec, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

// cancelQueuedTasks removes queued prompts during deletion, when the instance
// and its task history are being torn down.
func (p *Provisioner) cancelQueuedTasks(ctx context.Context, id, reason string) error {
	release, err := p.lockAgentTaskState(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	return p.cancelQueuedTasksUnlocked(ctx, id, reason)
}

func (p *Provisioner) cancelQueuedTasksUnlocked(ctx context.Context, id, reason string) error {
	requests, err := p.store.ListTaskRequests(ctx, id)
	if err != nil {
		return err
	}
	for _, cm := range requests {
		if cm.Labels[taskStateLabel] != "queued" {
			continue
		}
		req, err := decodeTaskRequest(cm)
		if err != nil {
			continue
		}
		now := time.Now().UTC()
		rec := TaskRecord{ID: req.ID, Kind: req.Request.Kind, Status: "Cancelled", CreatedAt: &req.CreatedAt, CompletedAt: &now, RequestedBy: req.RequestedBy, Preview: taskPreview(req.Request), Workdir: req.Request.Workdir, TimeoutSeconds: req.Request.TimeoutSeconds, Reason: truncate(reason, 1024), AutoContinue: autoContinueStatusWithReason(req.Request, "cancelled")}
		if req.Request.Kind == "chat" {
			if err := p.finishQueuedChatRun(ctx, id, req, reason); err != nil {
				return err
			}
			continue
		}
		if err := p.store.SaveTaskRecord(ctx, id, rec, ""); err != nil {
			return err
		}
	}
	return nil
}

// unstartedCancelRequests returns the cancel requests for tasks that never
// started (no pod UID recorded), other than the active one.
func unstartedCancelRequests(requests []*corev1.ConfigMap, activeID string) []*corev1.ConfigMap {
	var out []*corev1.ConfigMap
	for _, cm := range requests {
		if cm.Labels[taskStateLabel] != "cancel-requested" || cm.Annotations[taskPodUIDAnnotation] != "" {
			continue
		}
		if activeID != "" && cm.Labels[taskIDLabel] == activeID {
			continue
		}
		out = append(out, cm)
	}
	return out
}

func taskHandoffInstruction(req TaskRequest, maxBytes int, taskID string) string {
	if req.Handoff != nil && req.Handoff.Enabled != nil && !*req.Handoff.Enabled {
		return ""
	}
	request := ""
	if req.Handoff != nil {
		request = req.Handoff.Request
	}
	return TaskHandoffContract(request, maxBytes, taskHandoffPath(taskID))
}

func taskAutoContinueInstruction(req TaskRequest, maxBytes int, taskID string) string {
	return "Continue with the next unfinished step of this task. If everything is done or you are blocked, write the handoff now. Otherwise keep working and do not write a handoff yet.\n\n" + taskHandoffInstruction(req, maxBytes, taskID)
}

func firstNonZero(a, b int) int {
	if a != 0 {
		return a
	}
	return b
}
