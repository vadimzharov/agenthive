package instances

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

const (
	taskRequestPrefix          = "agenthive-task-req-"
	taskOutputRecordPrefix     = "agenthive-task-output-"
	chatRunResultPrefix        = "agenthive-chat-run-result-"
	taskStateLabel             = "agenthive.io/task-state"
	taskIDLabel                = "agenthive.io/task-id"
	taskKindLabel              = "agenthive.io/task-kind"
	chatRunResultLabel         = "agenthive.io/chat-run-result"
	taskKey                    = "request.json"
	taskOutputDataKey          = "output"
	taskHandoffDataKey         = "handoff"
	taskCancelActorAnnotation  = "agenthive.io/task-cancelled-by"
	taskPodUIDAnnotation       = "agenthive.io/task-pod-uid"
	taskStartedAnnotation      = "agenthive.io/task-started-at"
	taskHandoffLimitAnnotation = "agenthive.io/task-handoff-max-bytes"
	maxTaskPromptBytes         = 64 * 1024
	maxTaskOutputBytes         = 64 * 1024
	maxTaskHistory             = 20
	maxQueuedTasks             = 10
)

var ErrTaskNotFound = fmt.Errorf("task not found")
var ErrTaskConflict = fmt.Errorf("task cannot be started in the current instance state or queue")
var ErrTaskOutputNotFound = fmt.Errorf("task output not found")
var ErrTaskInvalid = fmt.Errorf("invalid task request")

func validTaskID(id string) bool {
	if len(id) != 16 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

type storedTaskRequest struct {
	ID              string      `json:"id"`
	Kind            string      `json:"kind,omitempty"`
	Request         TaskRequest `json:"request"`
	RequestedBy     string      `json:"requestedBy"`
	CreatedAt       time.Time   `json:"createdAt"`
	SessionID       string      `json:"sessionId,omitempty"`
	ContinuedFrom   string      `json:"continuedFrom,omitempty"`
	ContinueSession bool        `json:"continueSession,omitempty"`
}

func taskRequestName(instanceID, taskID string) string {
	return taskRequestPrefix + instanceID + "-" + taskID
}
func taskOutputRecordName(instanceID, taskID string) string {
	return taskOutputRecordPrefix + instanceID + "-" + taskID
}
func chatRunResultName(instanceID, runID string) string {
	return chatRunResultPrefix + instanceID + "-" + runID
}

type StoredChatRunResult struct {
	AgentID string            `json:"agentId"`
	RunID   string            `json:"runId"`
	Result  chatapi.RunResult `json:"result"`
}

func (s *Store) SaveChatRunResult(ctx context.Context, instanceID, runID string, result chatapi.RunResult) error {
	cr, err := s.GetCR(ctx, instanceID)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(StoredChatRunResult{AgentID: instanceID, RunID: runID, Result: result})
	if err != nil {
		return err
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: chatRunResultName(instanceID, runID), Namespace: s.namespace, Labels: map[string]string{managedByLabel: managedByValue, instanceIDLabel: instanceID, taskIDLabel: runID, chatRunResultLabel: "true"}, OwnerReferences: []metav1.OwnerReference{ownerRefTo(cr)}}, Data: map[string]string{taskKey: string(payload)}}
	if _, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{}); apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

func (s *Store) PendingChatRunResults(ctx context.Context) ([]StoredChatRunResult, error) {
	list, err := s.client.CoreV1().ConfigMaps(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: managedByLabel + "=" + managedByValue + "," + chatRunResultLabel + "=true"})
	if err != nil {
		return nil, err
	}
	out := make([]StoredChatRunResult, 0, len(list.Items))
	for i := range list.Items {
		var result StoredChatRunResult
		if err := json.Unmarshal([]byte(list.Items[i].Data[taskKey]), &result); err != nil {
			return nil, fmt.Errorf("decode chat run result %s: %w", list.Items[i].Name, err)
		}
		out = append(out, result)
	}
	return out, nil
}

func (s *Store) DeleteChatRunResult(ctx context.Context, instanceID, runID string) error {
	err := s.client.CoreV1().ConfigMaps(s.namespace).Delete(ctx, chatRunResultName(instanceID, runID), metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func newTaskID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Store) CreateTaskRequest(ctx context.Context, instanceID string, req TaskRequest, requester string) (TaskRecord, error) {
	return s.createTaskRequest(ctx, instanceID, "", req, requester)
}

func (s *Store) CreateChatRunRequest(ctx context.Context, instanceID, id, sessionID, text string, timeoutSeconds int, continueSession bool, requester string) (TaskRecord, error) {
	if !validTaskID(id) {
		return TaskRecord{}, fmt.Errorf("%w: invalid chat run ID", ErrTaskInvalid)
	}
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, taskRequestName(instanceID, id), metav1.GetOptions{})
	if err == nil {
		stored, decodeErr := decodeTaskRequest(cm)
		if decodeErr != nil || stored.ID != id || stored.Request.Kind != "chat" {
			return TaskRecord{}, fmt.Errorf("%w: task ID already exists", ErrTaskConflict)
		}
		return taskRecordFromRequest(stored, cm.Labels[taskStateLabel], 0), nil
	}
	if !apierrors.IsNotFound(err) {
		return TaskRecord{}, err
	}
	if resultCM, resultErr := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, chatRunResultName(instanceID, id), metav1.GetOptions{}); resultErr == nil {
		var saved StoredChatRunResult
		if decodeErr := json.Unmarshal([]byte(resultCM.Data[taskKey]), &saved); decodeErr != nil || saved.AgentID != instanceID || saved.RunID != id {
			return TaskRecord{}, fmt.Errorf("%w: invalid stored chat run result", ErrTaskConflict)
		}
		status := "Succeeded"
		if saved.Result.Outcome != chatapi.RunSucceeded {
			status = "Failed"
		}
		return TaskRecord{ID: id, Kind: "chat", Status: status, Preview: "Chat message"}, nil
	} else if !apierrors.IsNotFound(resultErr) {
		return TaskRecord{}, resultErr
	}
	req := TaskRequest{Instructions: text, TimeoutSeconds: timeoutSeconds, Workdir: "/workspace", sessionID: sessionID, Kind: "chat", ContinueSession: continueSession, OpenCodeTitle: "Chat message", handoffMaxBytes: chatapi.MaxReplyBytes}
	return s.createTaskRequest(ctx, instanceID, id, req, requester)
}

func (s *Store) createTaskRequest(ctx context.Context, instanceID, requestedID string, req TaskRequest, requester string) (TaskRecord, error) {
	cr, err := s.GetCR(ctx, instanceID)
	if err != nil {
		return TaskRecord{}, err
	}
	if cr.Spec.Mode == "task" {
		return TaskRecord{}, fmt.Errorf("%w: tasks are only supported on persistent instances", ErrTaskConflict)
	}
	if cr.Status.Phase != string(PhaseRunning) || cr.Status.WorkloadPhase != string(PhaseRunning) {
		return TaskRecord{}, fmt.Errorf("%w: agent is not Running", ErrTaskConflict)
	}
	if req.Handoff != nil && ValidateTaskHandoffRequest(req.Handoff.Request) != nil {
		return TaskRecord{}, fmt.Errorf("%w: invalid handoff request", ErrTaskInvalid)
	}
	if len([]byte(req.Instructions)) == 0 || len([]byte(req.Instructions)) > maxTaskPromptBytes || !utf8.ValidString(req.Instructions) || strings.ContainsRune(req.Instructions, 0) {
		return TaskRecord{}, fmt.Errorf("%w: instructions must be valid UTF-8 and between 1 byte and 64 KiB", ErrTaskInvalid)
	}
	if req.TimeoutSeconds == 0 {
		req.TimeoutSeconds = 3600
	}
	if req.TimeoutSeconds < 1 || req.TimeoutSeconds > 86400 {
		return TaskRecord{}, fmt.Errorf("%w: timeoutSeconds must be between 1 and 86400", ErrTaskInvalid)
	}
	if req.Kind == "chat" && (len(req.Repos) != 0 || req.ContinueTask != "" || req.AutoContinue != nil) {
		return TaskRecord{}, fmt.Errorf("%w: chat runs cannot clone repositories or auto-continue", ErrTaskInvalid)
	}
	for _, repo := range req.Repos {
		if err := ValidateSSHRepoURL(repo.URL); err != nil {
			return TaskRecord{}, fmt.Errorf("%w: repository URL must be a supported SSH URL", ErrTaskInvalid)
		}
		if err := validateRepoRef(repo.Ref); err != nil {
			return TaskRecord{}, fmt.Errorf("%w: repository branch or tag is invalid", ErrTaskInvalid)
		}
	}
	list, err := s.client.CoreV1().ConfigMaps(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: instanceIDLabel + "=" + instanceID + "," + taskStateLabel + "=queued"})
	if err != nil {
		return TaskRecord{}, err
	}
	if len(list.Items) >= maxQueuedTasks {
		return TaskRecord{}, fmt.Errorf("%w: task queue is full", ErrTaskConflict)
	}
	id := requestedID
	if id == "" {
		id, err = newTaskID()
		if err != nil {
			return TaskRecord{}, err
		}
	}
	now := time.Now().UTC()
	payload, err := json.Marshal(storedTaskRequest{ID: id, Kind: req.Kind, Request: req, RequestedBy: requester, CreatedAt: now, SessionID: req.sessionID, ContinuedFrom: req.continuedFrom, ContinueSession: req.ContinueSession})
	if err != nil {
		return TaskRecord{}, err
	}
	labels := map[string]string{managedByLabel: managedByValue, instanceIDLabel: instanceID, taskIDLabel: id, taskStateLabel: "queued"}
	if req.Kind != "" {
		labels[taskKindLabel] = req.Kind
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: taskRequestName(instanceID, id), Namespace: s.namespace, Labels: labels, OwnerReferences: []metav1.OwnerReference{ownerRefTo(cr)}}, Data: map[string]string{taskKey: string(payload)}}
	if _, err := s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{}); err != nil {
		return TaskRecord{}, err
	}
	return TaskRecord{ID: id, Kind: req.Kind, Status: "Queued", CreatedAt: &now, RequestedBy: requester, Preview: taskPreview(req), Workdir: taskWorkdir(req, id), TimeoutSeconds: req.TimeoutSeconds, ContinuedFrom: req.continuedFrom, QueuedCount: len(list.Items) + 1, Handoff: taskHandoffSummary(req), AutoContinue: initialAutoContinueStatus(req)}, nil
}

func taskRecordFromRequest(req storedTaskRequest, state string, queued int) TaskRecord {
	return TaskRecord{ID: req.ID, Kind: req.Request.Kind, Status: taskStatusFromState(state), CreatedAt: &req.CreatedAt, RequestedBy: req.RequestedBy, Preview: taskPreview(req.Request), Workdir: taskWorkdir(req.Request, req.ID), TimeoutSeconds: req.Request.TimeoutSeconds, SessionID: req.SessionID, ContinuedFrom: req.ContinuedFrom, QueuedCount: queued, Handoff: taskHandoffSummary(req.Request), AutoContinue: initialAutoContinueStatus(req.Request)}
}

func taskPreview(req TaskRequest) string {
	if req.Kind == "chat" {
		return "Chat message"
	}
	return truncate(strings.TrimSpace(req.Instructions), 2048)
}

func taskStatusFromState(state string) string {
	switch state {
	case "running", "cancel-requested":
		return "Running"
	case "completed":
		return "Succeeded"
	default:
		return "Queued"
	}
}

func (s *Store) ListTaskRequests(ctx context.Context, instanceID string) ([]*corev1.ConfigMap, error) {
	list, err := s.client.CoreV1().ConfigMaps(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: instanceIDLabel + "=" + instanceID + "," + managedByLabel + "=" + managedByValue})
	if err != nil {
		return nil, err
	}
	var out []*corev1.ConfigMap
	for i := range list.Items {
		if strings.HasPrefix(list.Items[i].Name, taskRequestPrefix) {
			out = append(out, list.Items[i].DeepCopy())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreationTimestamp.Equal(&out[j].CreationTimestamp) {
			return out[i].Name < out[j].Name
		}
		return out[i].CreationTimestamp.Before(&out[j].CreationTimestamp)
	})
	return out, nil
}

func decodeTaskRequest(cm *corev1.ConfigMap) (storedTaskRequest, error) {
	var req storedTaskRequest
	err := json.Unmarshal([]byte(cm.Data[taskKey]), &req)
	req.Request.Kind = req.Kind
	req.Request.ContinueSession = req.ContinueSession
	return req, err
}

func (s *Store) SetTaskRequestState(ctx context.Context, cm *corev1.ConfigMap, state string) error {
	latest, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, cm.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if latest.Labels == nil {
		latest.Labels = map[string]string{}
	}
	latest.Labels[taskStateLabel] = state
	_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, latest, metav1.UpdateOptions{})
	return err
}

func (s *Store) MarkTaskRunnerStarted(ctx context.Context, cm *corev1.ConfigMap, podUID string, started time.Time) error {
	latest, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, cm.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if latest.Labels == nil {
		latest.Labels = map[string]string{}
	}
	latest.Labels[taskStateLabel] = "running"
	if latest.Annotations == nil {
		latest.Annotations = map[string]string{}
	}
	latest.Annotations[taskPodUIDAnnotation] = podUID
	latest.Annotations[taskStartedAnnotation] = started.UTC().Format(time.RFC3339Nano)
	_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, latest, metav1.UpdateOptions{})
	return err
}

func (s *Store) SetTaskHandoffLimit(ctx context.Context, instanceID, taskID string, maxBytes int) error {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, taskRequestName(instanceID, taskID), metav1.GetOptions{})
	if err != nil {
		return err
	}
	if cm.Annotations == nil {
		cm.Annotations = map[string]string{}
	}
	cm.Annotations[taskHandoffLimitAnnotation] = strconv.Itoa(maxBytes)
	_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

func (s *Store) SaveTaskRecord(ctx context.Context, instanceID string, record TaskRecord, output string) error {
	if len(output) > maxTaskOutputBytes {
		output = output[len(output)-maxTaskOutputBytes:]
	}
	cr, err := s.GetCR(ctx, instanceID)
	if err != nil {
		return err
	}
	if record.Handoff == nil {
		record.Handoff = &TaskHandoffSummary{State: TaskHandoffMissing, Outcome: TaskHandoffUnspecified}
	} else if record.Status != "Queued" && record.Status != "Running" && record.Handoff.State == TaskHandoffPending && record.HandoffDetail == nil {
		record.Handoff = &TaskHandoffSummary{State: TaskHandoffMissing, Outcome: TaskHandoffUnspecified}
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: taskOutputRecordName(instanceID, record.ID), Namespace: s.namespace, Labels: map[string]string{managedByLabel: managedByValue, instanceIDLabel: instanceID, taskIDLabel: record.ID}, OwnerReferences: []metav1.OwnerReference{ownerRefTo(cr)}}, Data: taskOutputMap(output, record)}
	if _, err := s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{}); apierrors.IsAlreadyExists(err) {
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	var dropped []string
	if err := s.UpdateStatus(ctx, instanceID, func(st *v1alpha1.AgentInstanceStatus) {
		entry := v1alpha1.AgentTaskRecord{ID: record.ID, Kind: record.Kind, Status: record.Status, CreatedAt: metaTimePtr(record.CreatedAt), StartedAt: metaTimePtr(record.StartedAt), CompletedAt: metaTimePtr(record.CompletedAt), RequestedBy: record.RequestedBy, Preview: record.Preview, Workdir: record.Workdir, TimeoutSeconds: record.TimeoutSeconds, ExitCode: record.ExitCode, EndedBy: record.EndedBy, PodUID: record.PodUID, Reason: record.Reason, QueuedCount: record.QueuedCount, SessionID: record.SessionID, ContinuedFrom: record.ContinuedFrom, Handoff: &v1alpha1.AgentTaskHandoffSummary{State: string(record.Handoff.State), Outcome: string(record.Handoff.Outcome)}, AutoContinue: autoContinueStatusToAPI(record.AutoContinue)}
		found := false
		for i := range st.Tasks {
			if st.Tasks[i].ID == record.ID {
				st.Tasks[i] = entry
				found = true
				break
			}
		}
		if !found {
			st.Tasks = append([]v1alpha1.AgentTaskRecord{entry}, st.Tasks...)
		}
		sort.SliceStable(st.Tasks, func(i, j int) bool {
			ti, tj := st.Tasks[i].CreatedAt, st.Tasks[j].CreatedAt
			if ti == nil {
				return false
			}
			if tj == nil {
				return true
			}
			return ti.After(tj.Time)
		})
		normalCount := 0
		kept := st.Tasks[:0]
		for _, entry := range st.Tasks {
			if entry.Kind == "chat" {
				kept = append(kept, entry)
				continue
			}
			normalCount++
			if normalCount <= maxTaskHistory {
				kept = append(kept, entry)
			} else {
				dropped = append(dropped, entry.ID)
			}
		}
		st.Tasks = kept
		setActiveTaskSummary(st)
	}); err != nil {
		return err
	}
	for _, oldID := range dropped {
		_ = s.client.CoreV1().ConfigMaps(s.namespace).Delete(ctx, taskOutputRecordName(instanceID, oldID), metav1.DeleteOptions{})
	}
	if err := s.client.CoreV1().ConfigMaps(s.namespace).Delete(ctx, taskRequestName(instanceID, record.ID), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

func taskHandoffSummary(req TaskRequest) *TaskHandoffSummary {
	if req.Handoff != nil && req.Handoff.Enabled != nil && !*req.Handoff.Enabled {
		return &TaskHandoffSummary{State: TaskHandoffDisabled, Outcome: TaskHandoffUnspecified}
	}
	return &TaskHandoffSummary{State: TaskHandoffPending, Outcome: TaskHandoffUnspecified}
}
func handoffSummaryValue(v *v1alpha1.AgentTaskHandoffSummary) *TaskHandoffSummary {
	if v == nil {
		return nil
	}
	return &TaskHandoffSummary{State: TaskHandoffState(v.State), Outcome: TaskHandoffOutcome(v.Outcome)}
}
func taskOutputMap(output string, record TaskRecord) map[string]string {
	m := map[string]string{taskOutputDataKey: output}
	if record.HandoffDetail != nil {
		if record.Handoff.State == TaskHandoffSubmitted {
			m[taskHandoffDataKey] = record.HandoffBody
		}
		if record.HandoffDetail.CapturedAt == nil {
			now := time.Now().UTC()
			record.HandoffDetail.CapturedAt = &now
		}
		meta, _ := json.Marshal(record.HandoffDetail)
		m[taskHandoffDataKey+"-meta"] = string(meta)
	}
	return m
}

func (s *Store) TaskHandoff(ctx context.Context, instanceID, taskID string, summary *TaskHandoffSummary) (TaskHandoff, error) {
	if !validTaskID(taskID) {
		return TaskHandoff{}, ErrTaskNotFound
	}
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, taskOutputRecordName(instanceID, taskID), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		cm = &corev1.ConfigMap{}
	} else if err != nil {
		return TaskHandoff{}, err
	}
	result := TaskHandoff{TaskID: taskID, State: TaskHandoffMissing, Outcome: TaskHandoffUnspecified, Artifacts: []string{}}
	if summary != nil {
		result.State, result.Outcome = summary.State, summary.Outcome
	}
	if meta := cm.Data[taskHandoffDataKey+"-meta"]; meta != "" {
		var v TaskHandoff
		_ = json.Unmarshal([]byte(meta), &v)
		result.Outcome = v.Outcome
		result.Artifacts = v.Artifacts
		result.SizeBytes = v.SizeBytes
		result.Reason = v.Reason
		result.CapturedAt = v.CapturedAt
	}
	result.Body = cm.Data[taskHandoffDataKey]
	return result, nil
}

func (s *Store) TaskOutput(ctx context.Context, instanceID, taskID string) (string, error) {
	if !validTaskID(taskID) {
		return "", ErrTaskNotFound
	}
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, taskOutputRecordName(instanceID, taskID), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", ErrTaskOutputNotFound
	}
	if err != nil {
		return "", err
	}
	return cm.Data[taskOutputDataKey], nil
}

func (s *Store) DeleteTask(ctx context.Context, instanceID, taskID string) error {
	_ = s.client.CoreV1().ConfigMaps(s.namespace).Delete(ctx, taskRequestName(instanceID, taskID), metav1.DeleteOptions{})
	if err := s.client.CoreV1().ConfigMaps(s.namespace).Delete(ctx, taskOutputRecordName(instanceID, taskID), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return s.UpdateStatus(ctx, instanceID, func(st *v1alpha1.AgentInstanceStatus) {
		out := st.Tasks[:0]
		for _, r := range st.Tasks {
			if r.ID != taskID {
				out = append(out, r)
			}
		}
		st.Tasks = out
		setActiveTaskSummary(st)
	})
}

func setActiveTaskSummary(st *v1alpha1.AgentInstanceStatus) {
	st.ActiveTask = nil
	queued := 0
	for _, r := range st.Tasks {
		if r.Status == "Running" {
			st.ActiveTask = &v1alpha1.AgentActiveTask{ID: r.ID, Kind: r.Kind, Status: r.Status, StartedAt: r.StartedAt, Preview: r.Preview, QueuedCount: queued}
			return
		}
		if r.Status == "Queued" {
			queued++
		}
	}
	// Nothing running: summarise the next task to run. st.Tasks is newest
	// first and the queue is FIFO, so that is the last Queued record.
	for i := len(st.Tasks) - 1; i >= 0; i-- {
		if r := st.Tasks[i]; r.Status == "Queued" {
			st.ActiveTask = &v1alpha1.AgentActiveTask{ID: r.ID, Kind: r.Kind, Status: r.Status, StartedAt: r.StartedAt, Preview: r.Preview, QueuedCount: queued}
			return
		}
	}
}

func taskRecordFromCR(r v1alpha1.AgentTaskRecord) TaskRecord {
	return TaskRecord{ID: r.ID, Kind: r.Kind, Status: r.Status, CreatedAt: timePtr(r.CreatedAt), StartedAt: timePtr(r.StartedAt), CompletedAt: timePtr(r.CompletedAt), RequestedBy: r.RequestedBy, Preview: r.Preview, Workdir: r.Workdir, TimeoutSeconds: r.TimeoutSeconds, ExitCode: r.ExitCode, EndedBy: r.EndedBy, PodUID: r.PodUID, Reason: r.Reason, QueuedCount: r.QueuedCount, SessionID: r.SessionID, Continuable: r.SessionID != "", ContinuedFrom: r.ContinuedFrom, Handoff: handoffSummaryValue(r.Handoff), AutoContinue: autoContinueStatusFromAPI(r.AutoContinue)}
}

func initialAutoContinueStatus(req TaskRequest) *TaskAutoContinueStatus {
	if req.AutoContinue == nil {
		return nil
	}
	return &TaskAutoContinueStatus{MaxRounds: req.AutoContinue.MaxRounds, Round: 1}
}

func autoContinueStatusWithReason(req TaskRequest, reason string) *TaskAutoContinueStatus {
	status := initialAutoContinueStatus(req)
	if status != nil {
		status.StopReason = reason
	}
	return status
}

func autoContinueStatusToAPI(status *TaskAutoContinueStatus) *v1alpha1.AgentTaskAutoContinueStatus {
	if status == nil {
		return nil
	}
	return &v1alpha1.AgentTaskAutoContinueStatus{MaxRounds: status.MaxRounds, Round: status.Round, StopReason: status.StopReason}
}

func autoContinueStatusFromAPI(status *v1alpha1.AgentTaskAutoContinueStatus) *TaskAutoContinueStatus {
	if status == nil {
		return nil
	}
	return &TaskAutoContinueStatus{MaxRounds: status.MaxRounds, Round: status.Round, StopReason: status.StopReason}
}
