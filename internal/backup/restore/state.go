package restore

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// StateConfigMap holds the state of a restore into this install. While it
// says the restore isn't done, changing requests get 503 and the cleanups
// of child agents, webhook agents and agent keys are paused.
const StateConfigMap = "agenthive-restore"

const stateKey = "state.json"

// Phase is where a restore stands.
type Phase string

const (
	PhaseWriting    Phase = "writing"    // objects are being written
	PhaseIncomplete Phase = "incomplete" // writing failed; confirm again with the same file
	PhaseRestart    Phase = "restart"    // written; AgentHive must restart
	PhaseConnecting Phase = "connecting" // restarted; agents are being connected
	PhaseDone       Phase = "done"       // finished; the report stays until dismissed
)

// Results of writing one object.
const (
	ResultCreated   = "created"
	ResultReplaced  = "replaced" // a built-in or marker of the new install, or a resumed write
	ResultUnchanged = "unchanged"
	ResultSkipped   = "skipped"
	ResultFailed    = "failed"
)

// maxReportEntries bounds the report so that it fits in the ConfigMap.
// Created and unchanged objects are only counted.
const maxReportEntries = 2000

// ReportEntry is the result for one object: names and reasons only.
type ReportEntry struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Result string `json:"result"`
	Reason string `json:"reason,omitempty"`
}

// State is the content of StateConfigMap.
type State struct {
	Phase     Phase     `json:"phase"`
	Checksum  string    `json:"checksum"`
	StartedAt time.Time `json:"startedAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Error is why writing stopped, for PhaseIncomplete.
	Error           string            `json:"error,omitempty"`
	LeaveOutAPIKeys bool              `json:"leaveOutAPIKeys,omitempty"`
	StorageClasses  map[string]string `json:"storageClassReplacements,omitempty"`
	// Counts are the results per kind: Counts[kind][result].
	Counts    map[string]map[string]int `json:"counts"`
	Entries   []ReportEntry             `json:"entries"`
	Truncated bool                      `json:"truncated,omitempty"`
}

// Active reports whether a restore blocks the install.
func (s *State) Active() bool { return s != nil && s.Phase != PhaseDone }

// Reason is the 503 message while the restore is active.
func (s *State) Reason() string {
	switch s.Phase {
	case PhaseIncomplete:
		return "a restore from a backup is incomplete: an admin must confirm it again with the same file"
	case PhaseRestart:
		return "a restore from a backup is waiting for AgentHive to restart"
	case PhaseConnecting:
		return "a restore from a backup is connecting agents"
	}
	return "a restore from a backup is in progress"
}

func (s *State) record(e ReportEntry) {
	if s.Counts == nil {
		s.Counts = map[string]map[string]int{}
	}
	if s.Counts[e.Kind] == nil {
		s.Counts[e.Kind] = map[string]int{}
	}
	s.Counts[e.Kind][e.Result]++
	if e.Result == ResultCreated || e.Result == ResultUnchanged {
		return
	}
	if len(s.Entries) >= maxReportEntries {
		s.Truncated = true
		return
	}
	s.Entries = append(s.Entries, e)
}

// ReadState returns the restore's state, or nil when there is none.
func ReadState(ctx context.Context, kube kubernetes.Interface, namespace string) (*State, error) {
	cm, err := kube.CoreV1().ConfigMaps(namespace).Get(ctx, StateConfigMap, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the restore state: %w", err)
	}
	var s State
	if err := json.Unmarshal([]byte(cm.Data[stateKey]), &s); err != nil {
		// A state that can't be read still blocks: better than writing
		// over a restore that may be half done.
		return &State{Phase: PhaseIncomplete, Error: "the restore state can't be read"}, nil
	}
	return &s, nil
}

// Active reads the state and reports whether a restore blocks the install,
// and why.
func Active(ctx context.Context, kube kubernetes.Interface, namespace string) (bool, string, error) {
	s, err := ReadState(ctx, kube, namespace)
	if err != nil || !s.Active() {
		return false, "", err
	}
	return true, s.Reason(), nil
}

func writeState(ctx context.Context, kube kubernetes.Interface, namespace string, s *State) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	cms := kube.CoreV1().ConfigMaps(namespace)
	cm, err := cms.Get(ctx, StateConfigMap, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = cms.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: StateConfigMap, Namespace: namespace, Labels: map[string]string{"app.kubernetes.io/managed-by": "agenthive"}},
			Data:       map[string]string{stateKey: string(raw)},
		}, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	cm.Data = map[string]string{stateKey: string(raw)}
	_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

// AllowsConnecting reports whether the controller may connect records on
// hold: not while objects are written or AgentHive hasn't restarted yet,
// since a record connected before its status is written would be
// re-rendered.
func AllowsConnecting(ctx context.Context, kube kubernetes.Interface, namespace string) (bool, error) {
	s, err := ReadState(ctx, kube, namespace)
	if err != nil {
		return false, err
	}
	if s == nil {
		return true, nil
	}
	switch s.Phase {
	case PhaseWriting, PhaseIncomplete, PhaseRestart:
		return false, nil
	}
	return true, nil
}

// MarkRestarted moves a written restore to PhaseConnecting. AgentHive calls
// it at startup, after the migrations ran on the restored data.
func MarkRestarted(ctx context.Context, kube kubernetes.Interface, namespace string, now time.Time) (bool, error) {
	s, err := ReadState(ctx, kube, namespace)
	if err != nil || s == nil || s.Phase != PhaseRestart {
		return false, err
	}
	s.Phase = PhaseConnecting
	s.UpdatedAt = now.UTC()
	return true, writeState(ctx, kube, namespace, s)
}

// FinishConnecting ends a restore once no agent is waiting to be
// connected: the install is no longer blocked and the cleanups resume.
// The state, with its report, stays until it's dismissed. Agents left on
// hold (their namespace belongs to something else) are listed in it.
func FinishConnecting(ctx context.Context, kube kubernetes.Interface, namespace string, waiting int, leftOnHold []string, now time.Time) (bool, error) {
	s, err := ReadState(ctx, kube, namespace)
	if err != nil || s == nil || s.Phase != PhaseConnecting || waiting > 0 {
		return false, err
	}
	for _, id := range leftOnHold {
		s.record(ReportEntry{Kind: "AgentInstance", Name: id, Result: ResultSkipped, Reason: "left on hold: its namespace belongs to another agent or to none"})
	}
	s.Phase = PhaseDone
	s.UpdatedAt = now.UTC()
	return true, writeState(ctx, kube, namespace, s)
}
