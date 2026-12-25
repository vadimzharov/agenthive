package instances

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
)

const helperQuestionsConfigMapName = "agent-helper-questions"
const helperQuestionsKey = "questions"

var ErrHelperQuestionBusy = errors.New("caller already has an open helper question")

// HelperQuestion is durable routing metadata for a task used as a question.
// It deliberately contains no question or answer text.
type HelperQuestion struct {
	ID        string    `json:"id"`
	AgentID   string    `json:"agentId"`
	TaskID    string    `json:"taskId"`
	Owner     string    `json:"owner"`
	Place     string    `json:"place"`
	CreatedAt time.Time `json:"createdAt"`
	Open      bool      `json:"open"`
}

// ListHelperQuestions returns the stored question routing records.
func (s *AgentSettingsStore) ListHelperQuestions(ctx context.Context) ([]HelperQuestion, error) {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, helperQuestionsConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var questions []HelperQuestion
	if raw := cm.Data[helperQuestionsKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &questions); err != nil {
			return nil, err
		}
	}
	return questions, nil
}

// SaveHelperQuestion creates or replaces durable question routing metadata.
func (s *AgentSettingsStore) SaveHelperQuestion(ctx context.Context, question HelperQuestion) error {
	question.Open = true
	return s.updateHelperQuestions(ctx, func(questions []HelperQuestion) ([]HelperQuestion, error) {
		for i := range questions {
			if questions[i].ID == question.ID {
				if questions[i].Owner != question.Owner || questions[i].AgentID != question.AgentID {
					return nil, ErrHelperQuestionBusy
				}
				for j, existing := range questions {
					if j != i && existing.Owner == question.Owner && existing.Open {
						return nil, ErrHelperQuestionBusy
					}
				}
				questions[i] = question
				return questions, nil
			}
		}
		for _, existing := range questions {
			if existing.Owner == question.Owner && existing.Open {
				return nil, ErrHelperQuestionBusy
			}
		}
		questions = append(questions, question)
		return pruneHelperQuestions(questions), nil
	})
}

// CloseHelperQuestion releases the caller's open-question slot after its task
// reaches a terminal state.
func (s *AgentSettingsStore) CloseHelperQuestion(ctx context.Context, id string) error {
	return s.updateHelperQuestions(ctx, func(questions []HelperQuestion) ([]HelperQuestion, error) {
		for i := range questions {
			if questions[i].ID == id {
				questions[i].Open = false
				break
			}
		}
		return pruneHelperQuestions(questions), nil
	})
}

// CloseHelperQuestionForTask closes a question only if the task that reached
// a terminal state is still its current task. A follow-up may have replaced it
// while an earlier poll was finishing.
func (s *AgentSettingsStore) CloseHelperQuestionForTask(ctx context.Context, id, taskID string) error {
	return s.updateHelperQuestions(ctx, func(questions []HelperQuestion) ([]HelperQuestion, error) {
		for i := range questions {
			if questions[i].ID == id && questions[i].TaskID == taskID {
				questions[i].Open = false
				break
			}
		}
		return pruneHelperQuestions(questions), nil
	})
}

func pruneHelperQuestions(questions []HelperQuestion) []HelperQuestion {
	if len(questions) <= 200 {
		return questions
	}
	sort.SliceStable(questions, func(i, j int) bool { return questions[i].CreatedAt.Before(questions[j].CreatedAt) })
	for len(questions) > 200 {
		closed := -1
		for i := range questions {
			if !questions[i].Open {
				closed = i
				break
			}
		}
		if closed < 0 {
			break
		}
		questions = append(questions[:closed], questions[closed+1:]...)
	}
	return questions
}

// DeleteHelperQuestion removes one routing record.
func (s *AgentSettingsStore) DeleteHelperQuestion(ctx context.Context, id string) error {
	return s.updateHelperQuestions(ctx, func(questions []HelperQuestion) ([]HelperQuestion, error) {
		kept := questions[:0]
		for _, question := range questions {
			if question.ID != id {
				kept = append(kept, question)
			}
		}
		return kept, nil
	})
}

func (s *AgentSettingsStore) updateHelperQuestions(ctx context.Context, mutate func([]HelperQuestion) ([]HelperQuestion, error)) error {
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, helperQuestionsConfigMapName, metav1.GetOptions{})
		create := false
		if apierrors.IsNotFound(err) {
			cm = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: helperQuestionsConfigMapName, Namespace: s.namespace}, Data: map[string]string{}}
			create = true
		} else if err != nil {
			return err
		}
		var questions []HelperQuestion
		original := cm.Data[helperQuestionsKey]
		if original != "" {
			if err := json.Unmarshal([]byte(original), &questions); err != nil {
				return err
			}
		}
		questions, err = mutate(questions)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(questions)
		if err != nil {
			return err
		}
		if string(raw) == original {
			return nil
		}
		cm.Data[helperQuestionsKey] = string(raw)
		if create {
			_, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{})
			return err
		}
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
		return err
	})
}

// HelperAgentReason returns an empty string when spec can run as the question
// helper, or a stable reason code when it cannot.
func HelperAgentReason(spec StoredSpec) string {
	typeName := string(spec.AgentType)
	switch typeName {
	case string(AgentClaude), string(AgentCodex), string(AgentOpenCode), "pi":
	default:
		return "unsupported_agent_type"
	}
	if spec.Mode == "task" {
		return "not_persistent"
	}
	if !capabilityMapEnables(spec.Capabilities, "agenthive-docs") {
		return "agenthive_docs_required"
	}
	if capabilityMapEnables(spec.Capabilities, "agenthive-access") {
		return "agenthive_access_enabled"
	}
	if spec.K8sSandboxEnabled {
		return "kubernetes_sandbox_enabled"
	}
	return ""
}
