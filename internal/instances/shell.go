package instances

import (
	"context"
	"fmt"
	"io"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
)

// ErrPodNotRunning means ResolveShellTarget found the instance's pod/
// container, but it isn't in a state that can be exec'd into (still
// starting, or -- for a finished task-mode instance -- already
// terminated). Mapped to a 4xx by apiserver, same as ErrNotFound/
// ErrNoTerminal.
var ErrPodNotRunning = fmt.Errorf("instance's pod isn't running -- nothing to exec into")

// ShellTarget is what Exec needs to open a shell inside one instance's
// main container -- a Pod+container identity, unlike TerminalTarget
// (secrets.go), which resolves a Service for the existing ttyd reverse
// proxy. This feature talks to the Kubernetes API's own pods/exec
// subresource directly instead, so there's no Service/ttyd involved at
// all.
type ShellTarget struct {
	Namespace     string
	PodName       string
	ContainerName string
}

// ResolveShellTarget finds the running pod+container to exec into for
// name, and confirms it's actually in a state that can be exec'd into.
// Pod name comes from spec.podName() (workload.go); container name is a
// fixed lookup: "task" for a
// task-mode instance (charts/agenthive-instance/templates/task-job.yaml
// names its one container "task" regardless of agentType), "opencode"
// for persistent-mode opencode, "agent" for persistent-mode Claude/Codex
// (templates/statefulset.yaml's own container names).
func (p *Provisioner) ResolveShellTarget(ctx context.Context, name string) (ShellTarget, error) {
	spec, err := p.store.Get(ctx, name)
	if apierrors.IsNotFound(err) {
		return ShellTarget{}, ErrNotFound
	}
	if err != nil {
		return ShellTarget{}, err
	}

	var podName, containerName string
	if spec.Mode == "task" {
		pod, err := findTaskPod(ctx, p.k8s, *spec)
		if err != nil {
			return ShellTarget{}, fmt.Errorf("finding task pod: %w", err)
		}
		podName = pod.Name
		containerName = "task"
	} else {
		podName = spec.podName()
		containerName = "agent"
		if spec.AgentType == AgentOpenCode {
			containerName = "opencode"
		}
	}

	pod, err := p.k8s.CoreV1().Pods(spec.Namespace).Get(ctx, podName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return ShellTarget{}, ErrPodNotRunning
	}
	if err != nil {
		return ShellTarget{}, fmt.Errorf("getting pod %q: %w", podName, err)
	}
	if pod.Status.Phase != corev1.PodRunning {
		return ShellTarget{}, ErrPodNotRunning
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == containerName && !cs.Ready {
			return ShellTarget{}, ErrPodNotRunning
		}
	}

	return ShellTarget{Namespace: spec.Namespace, PodName: podName, ContainerName: containerName}, nil
}

// ResolveShellTargetByID resolves a shell target from an instance ID.
func (p *Provisioner) ResolveShellTargetByID(ctx context.Context, id string) (ShellTarget, error) {
	cr, err := p.store.GetCR(ctx, id)
	if err != nil {
		return ShellTarget{}, err
	}
	spec := crToSpec(cr)
	if spec.Mode == "task" {
		out, err := p.store.Get(ctx, spec.Name)
		if err == nil {
			spec.TaskOutput = out.TaskOutput
		}
	}

	var podName, containerName string
	if spec.Mode == "task" {
		pod, err := findTaskPod(ctx, p.k8s, spec)
		if err != nil {
			return ShellTarget{}, fmt.Errorf("finding task pod: %w", err)
		}
		podName = pod.Name
		containerName = "task"
	} else {
		podName = spec.podName()
		containerName = "agent"
		if spec.AgentType == AgentOpenCode {
			containerName = "opencode"
		}
	}

	pod, err := p.k8s.CoreV1().Pods(spec.Namespace).Get(ctx, podName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return ShellTarget{}, ErrPodNotRunning
	}
	if err != nil {
		return ShellTarget{}, fmt.Errorf("getting pod %q: %w", podName, err)
	}
	if pod.Status.Phase != corev1.PodRunning {
		return ShellTarget{}, ErrPodNotRunning
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == containerName && !cs.Ready {
			return ShellTarget{}, ErrPodNotRunning
		}
	}

	return ShellTarget{Namespace: spec.Namespace, PodName: podName, ContainerName: containerName}, nil
}

// execInResolvedTarget runs command in a pre-resolved ShellTarget.
func (p *Provisioner) execInResolvedTarget(ctx context.Context, target ShellTarget, command []string, stdin io.Reader, stdout io.Writer, sizeQueue remotecommand.TerminalSizeQueue) error {
	req := p.k8s.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(target.Namespace).
		Name(target.PodName).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: target.ContainerName,
			Command:   command,
			Stdin:     true,
			Stdout:    true,
			Stderr:    true,
			TTY:       true,
		}, scheme.ParameterCodec)

	executor, err := remotecommand.NewSPDYExecutor(p.restConfig, "POST", req.URL())
	if err != nil {
		return fmt.Errorf("creating exec stream: %w", err)
	}

	return executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdin:             stdin,
		Stdout:            stdout,
		Tty:               true,
		TerminalSizeQueue: sizeQueue,
	})
}

// execInTarget resolves the shell target for name and runs command in
// the pod's container, bridging stdin/stdout/resize.  Used by both Exec
// (root shell) and ExecAgent (agent-uid shell).
func (p *Provisioner) execInTarget(ctx context.Context, name string, command []string, stdin io.Reader, stdout io.Writer, sizeQueue remotecommand.TerminalSizeQueue) error {
	target, err := p.ResolveShellTarget(ctx, name)
	if err != nil {
		return err
	}
	return p.execInResolvedTarget(ctx, target, command, stdin, stdout, sizeQueue)
}

// Exec opens an interactive shell inside name's main container, bridging
// stdin/stdout/resize with the caller -- the apiserver layer (shell.go in
// internal/apiserver) is what actually adapts a browser WebSocket
// connection to these io.Reader/io.Writer/TerminalSizeQueue shapes; this
// method knows nothing about WebSockets or HTTP at all, only the
// Kubernetes side.
//
// "cd /workspace" first (silently falling back to the container's
// default directory if that path doesn't exist, e.g. a task-mode
// instance with no cloneRepo) lands the admin somewhere immediately
// useful -- matching the actual reason this feature exists: checking
// files and running commands in context, not landing in an empty "/".
func (p *Provisioner) Exec(ctx context.Context, name string, stdin io.Reader, stdout io.Writer, sizeQueue remotecommand.TerminalSizeQueue) error {
	return p.execInTarget(ctx, name, []string{"/bin/sh", "-c", "cd /workspace 2>/dev/null; exec /bin/sh"}, stdin, stdout, sizeQueue)
}

// ExecByID opens an interactive shell using a pre-resolved ShellTarget.
func (p *Provisioner) ExecByID(ctx context.Context, target ShellTarget, stdin io.Reader, stdout io.Writer, sizeQueue remotecommand.TerminalSizeQueue) error {
	return p.execInResolvedTarget(ctx, target, []string{"/bin/sh", "-c", "cd /workspace 2>/dev/null; exec /bin/sh"}, stdin, stdout, sizeQueue)
}

// agentShellScript is the single-script that discovers the agent process,
// prints an identity banner, and drops to the agent's uid/gid via su-exec.
// Decision 1 from the approved plan: one exec, not two. The script runs
// as root (the exec default), reads /proc to find the agent process, then
// execs su-exec to drop privileges. If su-exec is missing it exits
// non-zero with a banner (no root fallback on the agent tab).
//
// When the uid resolves to a passwd name, uses su-exec "$AGENT_USER"
// (name form) so initgroups sets the full supplementary groups — matching
// what the agent entrypoint does.  Falls back to uid:gid only when there
// is no passwd entry.
//
// AH_PROC and AH_PASSWD allow tests to inject fake filesystem paths;
// the production exec never sets them.  AH_DRY_RUN=1 prints resolved
// values and exits without calling su-exec.
const agentShellScript = `
PROC="${AH_PROC:-/proc}"
PASSWD="${AH_PASSWD:-/etc/passwd}"
# --- discovery ---
AGENT_PID=""
AGENT_UID=""
AGENT_GID=""
for f in "$PROC"/[0-9]*/status; do
  pid="${f#$PROC/}"; pid="${pid%%/*}"
  [ "$pid" = "$$" ] && continue
  [ "$pid" = "1" ] && continue
  ppid=$(awk '/^PPid:/{print $2}' "$f" 2>/dev/null)
  [ "$ppid" != "1" ] && continue
  if [ -z "$AGENT_PID" ] || [ "$pid" -lt "$AGENT_PID" ]; then
    AGENT_PID="$pid"
    AGENT_UID=$(awk '/^Uid:/{print $2}' "$f" 2>/dev/null)
    AGENT_GID=$(awk '/^Gid:/{print $2}' "$f" 2>/dev/null)
  fi
done
if [ -z "$AGENT_UID" ]; then
  AGENT_UID=1000
  AGENT_GID=1000
fi
# Resolve username and HOME from /etc/passwd
USER_INFO=$(awk -F: -v u="$AGENT_UID" '$3==u{print $1":"$6; exit}' "$PASSWD" 2>/dev/null)
AGENT_USER="${USER_INFO%%:*}"
AGENT_HOME="${USER_INFO#*:}"
HAS_PASSWD=0
if [ -n "$AGENT_USER" ]; then
  HAS_PASSWD=1
else
  AGENT_USER="uid $AGENT_UID"
fi
if [ -z "$AGENT_HOME" ]; then
  AGENT_HOME="/workspace"
fi
# Determine shell
SHELL="sh"
if command -v bash >/dev/null 2>&1; then
  SHELL="bash"
fi
# --- banner ---
if [ -z "$AGENT_PID" ]; then
  printf '\r\n[agenthive] note: agent process not found, using uid %s\r\n' "$AGENT_UID"
fi
printf '\r\n[agenthive] shell running as uid %s (%s), HOME=%s, %s\r\n' "$AGENT_UID" "$AGENT_USER" "$AGENT_HOME" "$SHELL"
# --- dry-run (tests only) ---
if [ "${AH_DRY_RUN}" = "1" ]; then
  printf '[dry-run] AGENT_PID=%s AGENT_UID=%s AGENT_GID=%s AGENT_USER=%s AGENT_HOME=%s SHELL=%s HAS_PASSWD=%s\n' \
    "$AGENT_PID" "$AGENT_UID" "$AGENT_GID" "$AGENT_USER" "$AGENT_HOME" "$SHELL" "$HAS_PASSWD"
  exit 0
fi
# --- drop and exec ---
if ! command -v su-exec >/dev/null 2>&1; then
  printf '\r\n[agenthive] su-exec not found; cannot drop to the agent user\r\n'
  exit 1
fi
cd /workspace 2>/dev/null
if [ "$HAS_PASSWD" = "1" ]; then
  exec su-exec "$AGENT_USER" env HOME="$AGENT_HOME" USER="$AGENT_USER" LOGNAME="$AGENT_USER" "$SHELL" -c "cd /workspace 2>/dev/null; exec $SHELL"
else
  exec su-exec "${AGENT_UID}:${AGENT_GID}" env HOME="$AGENT_HOME" USER="$AGENT_USER" LOGNAME="$AGENT_USER" "$SHELL" -c "cd /workspace 2>/dev/null; exec $SHELL"
fi
`

// ExecAgent opens an interactive shell inside name's main container,
// running as the agent's uid/gid (not root). It uses a single exec call
// with agentShellScript that discovers the agent process, prints an
// identity banner, and drops privileges via su-exec.
func (p *Provisioner) ExecAgent(ctx context.Context, name string, stdin io.Reader, stdout io.Writer, sizeQueue remotecommand.TerminalSizeQueue) error {
	script := strings.TrimSpace(agentShellScript)
	return p.execInTarget(ctx, name, []string{"/bin/sh", "-c", script}, stdin, stdout, sizeQueue)
}

// ExecAgentByID opens an interactive shell using a pre-resolved ShellTarget,
// running as the agent's uid/gid (not root).
func (p *Provisioner) ExecAgentByID(ctx context.Context, target ShellTarget, stdin io.Reader, stdout io.Writer, sizeQueue remotecommand.TerminalSizeQueue) error {
	script := strings.TrimSpace(agentShellScript)
	return p.execInResolvedTarget(ctx, target, []string{"/bin/sh", "-c", script}, stdin, stdout, sizeQueue)
}
