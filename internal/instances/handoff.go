package instances

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const (
	DefaultTaskHandoffMaxBytes = 8192
	MaxTaskHandoffRequestBytes = 2 * 1024
	MaxTaskHandoffArtifacts    = 20
	TaskModeHandoffPath        = "/workspace/.agenthive-handoff.md"
)

var ErrInvalidTaskHandoffRequest = errors.New("invalid taskHandoff request")

type TaskHandoffState string

const (
	TaskHandoffPending   TaskHandoffState = "pending"
	TaskHandoffSubmitted TaskHandoffState = "submitted"
	TaskHandoffMissing   TaskHandoffState = "missing"
	TaskHandoffInvalid   TaskHandoffState = "invalid"
	TaskHandoffDisabled  TaskHandoffState = "disabled"
)

type TaskHandoffOutcome string

const (
	TaskHandoffUnspecified TaskHandoffOutcome = "unspecified"
	TaskHandoffCompleted   TaskHandoffOutcome = "completed"
	TaskHandoffPartial     TaskHandoffOutcome = "partial"
	TaskHandoffBlocked     TaskHandoffOutcome = "blocked"
	TaskHandoffFailed      TaskHandoffOutcome = "failed"
)

type TaskHandoffSummary struct {
	State   TaskHandoffState   `json:"state"`
	Outcome TaskHandoffOutcome `json:"outcome"`
}

type TaskModeHandoffSummary struct {
	Run        int                `json:"run"`
	State      TaskHandoffState   `json:"state"`
	Outcome    TaskHandoffOutcome `json:"outcome"`
	CapturedAt *time.Time         `json:"capturedAt,omitempty"`
}

type TaskModeHandoff struct {
	Run        int                `json:"run"`
	State      TaskHandoffState   `json:"state"`
	Outcome    TaskHandoffOutcome `json:"outcome"`
	Body       string             `json:"body,omitempty"`
	SizeBytes  int                `json:"sizeBytes,omitempty"`
	Reason     string             `json:"reason,omitempty"`
	Artifacts  []string           `json:"artifacts,omitempty"`
	CapturedAt *time.Time         `json:"capturedAt,omitempty"`
}

// TaskModeHandoff returns the captured handoff for one task-mode run.
func (p *Provisioner) TaskModeHandoff(ctx context.Context, instanceID string, run int) (*TaskModeHandoff, error) {
	return p.store.TaskModeHandoff(ctx, instanceID, run)
}

// TaskModeHandoffs returns captured handoff summaries for retained runs.
func (p *Provisioner) TaskModeHandoffs(ctx context.Context, instanceID string) ([]TaskModeHandoffSummary, error) {
	return p.store.TaskModeHandoffs(ctx, instanceID)
}

type TaskHandoff struct {
	TaskID     string             `json:"taskId"`
	State      TaskHandoffState   `json:"state"`
	Outcome    TaskHandoffOutcome `json:"outcome"`
	Artifacts  []string           `json:"artifacts"`
	Body       string             `json:"body"`
	SizeBytes  int                `json:"sizeBytes"`
	CapturedAt *time.Time         `json:"capturedAt"`
	Reason     string             `json:"reason"`
}

type TaskHandoffRequest struct {
	Enabled *bool  `json:"enabled,omitempty"`
	Request string `json:"request,omitempty"`
}

// TaskHandoffContract is appended only to the run-time instructions; callers
// should preserve the original request for storage and display.
func TaskHandoffContract(request string, maxBytes int, handoffPath string) string {
	contract := fmt.Sprintf(`

## Task handoff
Write your final handoff to %s (also in AGENTHIVE_HANDOFF_FILE). The path is different for every task run: use this one, not one from an earlier run. Use Markdown, optionally beginning with YAML front matter containing outcome (completed, partial, blocked, or failed) and artifacts (at most 20 strings). Keep the entire file within AGENTHIVE_HANDOFF_MAX_BYTES (%d bytes). The handoff is collected when this run ends. Before writing the handoff and finishing, stop every background job and process you started. Write it last, after completing your work and validation.`, handoffPath, maxBytes)
	if request != "" {
		contract += "\n\nAdditional handoff request: " + request
	}
	return contract
}

func ValidateTaskHandoffRequest(request string) error {
	if !utf8.ValidString(request) || strings.ContainsRune(request, 0) || len([]byte(request)) > MaxTaskHandoffRequestBytes {
		return fmt.Errorf("%w: request must be valid UTF-8, contain no NUL, and be at most %d bytes", ErrInvalidTaskHandoffRequest, MaxTaskHandoffRequestBytes)
	}
	return nil
}

func taskHandoffEnabled(request *TaskHandoffRequest) bool {
	return request == nil || request.Enabled == nil || *request.Enabled
}

type taskHandoffFrontMatter struct {
	Outcome   string   `yaml:"outcome"`
	Artifacts []string `yaml:"artifacts"`
}

// ParseTaskHandoff validates the complete file before parsing; invalid bodies
// are never returned or truncated.
func ParseTaskHandoff(data []byte, maxBytes int) (TaskHandoff, error) {
	invalid := func(reason string) (TaskHandoff, error) {
		return TaskHandoff{State: TaskHandoffInvalid, Outcome: TaskHandoffUnspecified, Reason: reason, SizeBytes: len(data)}, nil
	}
	if maxBytes != 8192 && maxBytes != 16384 {
		return invalid("configured handoff size limit is invalid")
	}
	if len(data) > maxBytes {
		return invalid(fmt.Sprintf("handoff exceeds the %d byte limit", maxBytes))
	}
	if !utf8.Valid(data) {
		return invalid("handoff is not valid UTF-8")
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return invalid("handoff contains a NUL byte")
	}
	body := string(data)
	outcome := TaskHandoffUnspecified
	artifacts := []string{}
	if strings.HasPrefix(body, "---\n") {
		front, rest, ok := strings.Cut(body[4:], "\n---\n")
		if ok {
			var meta taskHandoffFrontMatter
			if err := yaml.Unmarshal([]byte(front), &meta); err != nil {
				return invalid("handoff front matter is invalid YAML")
			}
			if len(meta.Artifacts) > MaxTaskHandoffArtifacts {
				return invalid(fmt.Sprintf("handoff has more than %d artifacts", MaxTaskHandoffArtifacts))
			}
			for _, artifact := range meta.Artifacts {
				if !utf8.ValidString(artifact) || strings.ContainsRune(artifact, 0) {
					return invalid("handoff artifact is invalid")
				}
			}
			switch TaskHandoffOutcome(meta.Outcome) {
			case TaskHandoffCompleted, TaskHandoffPartial, TaskHandoffBlocked, TaskHandoffFailed:
				outcome = TaskHandoffOutcome(meta.Outcome)
			}
			artifacts = meta.Artifacts
			body = rest
		}
	}
	return TaskHandoff{State: TaskHandoffSubmitted, Outcome: outcome, Artifacts: artifacts, Body: body, SizeBytes: len(data)}, nil
}
