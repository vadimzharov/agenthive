package instances

import (
	"context"
	"fmt"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	workspaceRoleLabel    = "agenthive.io/workspace-helper"
	workspaceContainer    = "workspace"
	workspaceIdleTimeout  = 30 * time.Minute
	workspaceMaxLifetime  = 8 * time.Hour
	workspaceReapInterval = time.Minute
)

var ErrWorkspaceConflict = fmt.Errorf("workspace helper is open; close it first")
var ErrWorkspaceUnavailable = fmt.Errorf("workspace is only available for a finished task with an existing workspace volume")

// WorkspaceCredentials contains credential names only. Secret data is never
// returned to API callers.
type WorkspaceCredentials struct {
	Env      []string `json:"env"`
	SSH      []string `json:"ssh"`
	Registry []string `json:"registry"`
}

// WorkspaceStatus describes the helper pod without exposing its Secret data.
type WorkspaceStatus struct {
	Status               string               `json:"status"`
	PodReady             bool                 `json:"podReady"`
	IdleSince            time.Time            `json:"idleSince"`
	IdleDeadline         time.Time            `json:"idleDeadline"`
	IdleSecondsRemaining int64                `json:"idleSecondsRemaining"`
	ClosesAt             time.Time            `json:"closesAt"`
	Credentials          WorkspaceCredentials `json:"credentials"`
}

type workspaceSession struct {
	lastDetached time.Time
	attached     int
}

type workspaceSessions struct {
	mu      sync.Mutex
	byID    map[string]*workspaceSession
	started time.Time
}

func (p *Provisioner) workspacePodName(id string) string { return "workspace-" + id }

func (p *Provisioner) findWorkspacePod(ctx context.Context, spec StoredSpec) (*corev1.Pod, error) {
	pod, err := p.k8s.CoreV1().Pods(spec.Namespace).Get(ctx, p.workspacePodName(spec.ID), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if pod.Labels["agenthive.io/instance-id"] != spec.ID || pod.Labels[workspaceRoleLabel] != "true" {
		return nil, fmt.Errorf("workspace helper ownership labels do not match")
	}
	return pod, nil
}

// WorkspaceStatus returns status for an existing helper. After a controller
// restart, its in-memory idle clock begins at max(pod creation, controller
// start), granting up to one fresh idle window without pod annotation RBAC.
func (p *Provisioner) WorkspaceStatus(ctx context.Context, id string) (WorkspaceStatus, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return WorkspaceStatus{}, ErrNotFound
	}
	if err != nil {
		return WorkspaceStatus{}, err
	}
	if spec.Mode != "task" {
		return WorkspaceStatus{}, ErrWorkspaceUnavailable
	}
	pod, err := p.findWorkspacePod(ctx, *spec)
	if err != nil {
		return WorkspaceStatus{}, err
	}
	if pod == nil {
		return WorkspaceStatus{Status: "closed", Credentials: workspaceCredentialNames(*spec)}, nil
	}
	return p.workspaceStatusForPod(*spec, pod, time.Now()), nil
}

func workspaceCredentialNames(spec StoredSpec) WorkspaceCredentials {
	return WorkspaceCredentials{Env: append([]string{}, spec.EnvCredentialNames...), SSH: nonEmptyCredentialName(spec.SSHCredentialName), Registry: append([]string{}, spec.DockerConfigCredentialNames...)}
}

func nonEmptyCredentialName(name string) []string {
	if name == "" {
		return []string{}
	}
	return []string{name}
}

func (p *Provisioner) workspaceStatusForPod(spec StoredSpec, pod *corev1.Pod, now time.Time) WorkspaceStatus {
	created := pod.CreationTimestamp.Time
	if created.IsZero() {
		created = now
	}
	idleSince := created
	if s := p.workspaceSessions.get(spec.ID, created); s != nil {
		idleSince = s
	}
	deadline := idleSince.Add(workspaceIdleTimeout)
	closesAt := created.Add(workspaceMaxLifetime)
	if closesAt.Before(deadline) {
		deadline = closesAt
	}
	status := "starting"
	ready := false
	if pod.Status.Phase == corev1.PodRunning && pod.DeletionTimestamp == nil {
		status, ready = "open", true
	}
	remaining := int64(deadline.Sub(now).Seconds() + 0.999)
	if remaining < 0 {
		remaining = 0
	}
	return WorkspaceStatus{Status: status, PodReady: ready, IdleSince: idleSince, IdleDeadline: deadline, IdleSecondsRemaining: remaining, ClosesAt: closesAt, Credentials: workspaceCredentialNames(spec)}
}

func (s *workspaceSessions) get(id string, created time.Time) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID == nil {
		s.byID = map[string]*workspaceSession{}
	}
	entry := s.byID[id]
	if entry == nil {
		base := created
		if s.started.After(base) {
			base = s.started
		}
		entry = &workspaceSession{lastDetached: base}
		s.byID[id] = entry
	}
	return entry.lastDetached
}
