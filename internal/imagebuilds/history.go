package imagebuilds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const (
	BuildHistoryConfigMapName = "agenthive-image-builds"
	MaxBuildHistory           = 50
	BuildPending              = "Pending"
	BuildRunning              = "Running"
	BuildSucceeded            = "Succeeded"
	BuildFailed               = "Failed"
	BuildCancelled            = "Cancelled"
)

var ErrBuildNotFound = errors.New("image build not found")

type BuildRecord struct {
	ID           string `json:"id"`
	Recipe       string `json:"recipe"`
	Tag          string `json:"tag"`
	Reference    string `json:"reference"`
	Status       string `json:"status"`
	Error        string `json:"error,omitempty"`
	StartedBy    string `json:"startedBy"`
	CancelledBy  string `json:"cancelledBy,omitempty"`
	StartedAt    string `json:"startedAt"`
	FinishedAt   string `json:"finishedAt,omitempty"`
	JobName      string `json:"jobName"`
	DefinitionID string `json:"definitionID,omitempty"`  // agent definition ID this build targets (agent recipes only)
	CLIVersion   string `json:"cliVersion,omitempty"`    // CLI version baked into the image (agent recipes only)
}

type HistoryStore struct {
	client    kubernetes.Interface
	namespace string
}

func NewHistoryStore(client kubernetes.Interface, namespace string) *HistoryStore {
	return &HistoryStore{client: client, namespace: namespace}
}

func (s *HistoryStore) List(ctx context.Context) ([]BuildRecord, error) {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, BuildHistoryConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return []BuildRecord{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]BuildRecord, 0, len(cm.Data))
	for id, raw := range cm.Data {
		var record BuildRecord
		if err := json.Unmarshal([]byte(raw), &record); err != nil {
			return nil, fmt.Errorf("decoding image build %q: %w", id, err)
		}
		if record.ID != id {
			return nil, fmt.Errorf("image build key %q does not match its ID", id)
		}
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt > out[j].StartedAt })
	return out, nil
}

func (s *HistoryStore) Get(ctx context.Context, id string) (BuildRecord, error) {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, BuildHistoryConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return BuildRecord{}, ErrBuildNotFound
	}
	if err != nil {
		return BuildRecord{}, err
	}
	raw, ok := cm.Data[id]
	if !ok {
		return BuildRecord{}, ErrBuildNotFound
	}
	var record BuildRecord
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		return BuildRecord{}, fmt.Errorf("decoding image build %q: %w", id, err)
	}
	return record, nil
}

func (s *HistoryStore) Create(ctx context.Context, record BuildRecord) error {
	if record.ID == "" || record.Recipe == "" || record.Tag == "" || record.JobName == "" || record.StartedAt == "" || (record.Status != BuildPending && record.Status != BuildFailed) {
		return fmt.Errorf("build record requires id, recipe, tag, jobName, startedAt, and Pending or Failed status")
	}
	return s.mutate(ctx, func(data map[string]string) error {
		if _, exists := data[record.ID]; exists {
			return fmt.Errorf("image build %q already exists", record.ID)
		}
		encoded, err := json.Marshal(record)
		if err != nil {
			return err
		}
		data[record.ID] = string(encoded)
		trimBuildHistory(data)
		return nil
	})
}

func (s *HistoryStore) Update(ctx context.Context, record BuildRecord) error {
	return s.mutate(ctx, func(data map[string]string) error {
		raw, ok := data[record.ID]
		if !ok {
			return ErrBuildNotFound
		}
		var old BuildRecord
		if err := json.Unmarshal([]byte(raw), &old); err != nil {
			return err
		}
		if terminalBuildStatus(old.Status) && record.Status == BuildRunning {
			return fmt.Errorf("finished image build cannot return to Running")
		}
		if !validBuildTransition(old.Status, record.Status) {
			return fmt.Errorf("invalid image build status transition %s to %s", old.Status, record.Status)
		}
		encoded, err := json.Marshal(record)
		if err != nil {
			return err
		}
		data[record.ID] = string(encoded)
		return nil
	})
}

func terminalBuildStatus(status string) bool {
	return status == BuildSucceeded || status == BuildFailed || status == BuildCancelled
}

func validBuildTransition(from, to string) bool {
	if from == to {
		return true
	}
	switch from {
	case BuildPending:
		return to == BuildRunning || to == BuildSucceeded || to == BuildCancelled || to == BuildFailed
	case BuildRunning:
		return terminalBuildStatus(to)
	default:
		return false
	}
}

func trimBuildHistory(data map[string]string) {
	if len(data) <= MaxBuildHistory {
		return
	}
	type entry struct{ id, startedAt string }
	entries := make([]entry, 0, len(data))
	for id, raw := range data {
		var r BuildRecord
		_ = json.Unmarshal([]byte(raw), &r)
		entries = append(entries, entry{id, r.StartedAt})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].startedAt == entries[j].startedAt {
			return entries[i].id > entries[j].id
		}
		return entries[i].startedAt > entries[j].startedAt
	})
	for _, old := range entries[MaxBuildHistory:] {
		delete(data, old.id)
	}
}

func (s *HistoryStore) mutate(ctx context.Context, change func(map[string]string) error) error {
	cms := s.client.CoreV1().ConfigMaps(s.namespace)
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		cm, err := cms.Get(ctx, BuildHistoryConfigMapName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			cm = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: BuildHistoryConfigMapName, Namespace: s.namespace}, Data: map[string]string{}}
			if err := change(cm.Data); err != nil {
				return err
			}
			_, err = cms.Create(ctx, cm, metav1.CreateOptions{})
			return err
		}
		if err != nil {
			return err
		}
		if cm.Data == nil {
			cm.Data = map[string]string{}
		}
		if err := change(cm.Data); err != nil {
			return err
		}
		_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
		return err
	})
}
