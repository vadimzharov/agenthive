package instances

import (
	"bytes"
	"context"
	"fmt"
	"strings"
)

// ProcessRestartUnavailable is returned when a process restart cannot be
// performed (old entrypoint, not a web agent, restart pending, etc.).
// The Reason field is machine-readable for the UI.
type ProcessRestartUnavailable struct {
	Reason string
}

func (e *ProcessRestartUnavailable) Error() string {
	switch e.Reason {
	case "old-entrypoint":
		return "agent pod has an outdated entrypoint; use Update + Restart to apply the new entrypoint first"
	case "restart-pending":
		return "a pending change requires a full pod restart first"
	case "not-running":
		return "instance is not running"
	case "task-mode":
		return "task-mode instances can't use process restart"
	case "not-web-agent":
		return "process restart is only available for web agents"
	case "not-provisioned":
		return "instance is still being created"
	default:
		return "process restart is not available"
	}
}

// RestartProcess restarts the agent web process inside a running pod
// without replacing the pod (#1018). It sends SIGHUP to the supervisor
// shell (identified by /tmp/agenthive-supervisor.pid), which terminates
// the current agent process and starts a new one.
//
// Returns ProcessRestartUnavailable with a machine-readable Reason when
// the restart cannot proceed. The caller should fall back to a full pod
// restart (Restart) in those cases.
func (p *Provisioner) RestartProcess(ctx context.Context, id string) (*Instance, error) {
	spec, err := p.store.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if spec.onHold() {
		return nil, ErrRestoreHold
	}
	if spec.notDeployed() {
		return nil, ErrNotDeployed
	}

	// Validate: not task-mode
	if spec.Mode == "task" {
		return nil, &ProcessRestartUnavailable{Reason: "task-mode"}
	}

	// Validate: not provisioning
	if spec.Provisioning {
		return nil, &ProcessRestartUnavailable{Reason: "not-provisioned"}
	}

	// Validate: not stopped
	if spec.Stopped {
		return nil, &ProcessRestartUnavailable{Reason: "not-running"}
	}

	// Validate: web agent (agent_kind=web, not terminal)
	if isTerminalAgent(spec.AgentType) {
		return nil, &ProcessRestartUnavailable{Reason: "not-web-agent"}
	}

	// Validate: no pending restart (computed at request time)
	restartState := p.computeRestartState(ctx, *spec)
	if restartState.RestartPending {
		return nil, &ProcessRestartUnavailable{Reason: "restart-pending"}
	}

	// Resolve the pod
	target, err := p.ResolveShellTarget(ctx, id)
	if err != nil {
		if err == ErrPodNotRunning {
			return nil, &ProcessRestartUnavailable{Reason: "not-running"}
		}
		return nil, fmt.Errorf("resolving pod: %w", err)
	}

	// Cancel any active task before restarting
	releaseTaskLock, err := p.lockAgentTaskState(ctx, id)
	if err != nil {
		return nil, err
	}
	defer releaseTaskLock()
	if err := p.cancelActiveTaskUnlocked(ctx, id, "cancelled: agent process restarted by "+firstNonEmpty(ActorFrom(ctx), "user")); err != nil {
		return nil, fmt.Errorf("cancelling active task: %w", err)
	}

	// Check for supervisor PID file and send HUP
	script := `if [ -f /tmp/agenthive-supervisor.pid ]; then kill -HUP "$(cat /tmp/agenthive-supervisor.pid)" && echo ok || echo fail; else echo old-entrypoint; fi`
	cmd := []string{"sh", "-c", script}

	var stdout bytes.Buffer
	err = p.execNonInteractive(ctx, target, cmd, nil, &stdout)
	if err != nil {
		return nil, fmt.Errorf("exec into pod: %w", err)
	}

	result := strings.TrimSpace(stdout.String())
	switch result {
	case "ok":
		return p.toInstance(ctx, *spec), nil
	case "old-entrypoint":
		return nil, &ProcessRestartUnavailable{Reason: "old-entrypoint"}
	default:
		return nil, fmt.Errorf("unexpected response from pod: %q", result)
	}
}
