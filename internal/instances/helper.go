package instances

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

const helperQuestionsKey = "helper.questions"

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
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return nil, err
	}
	var questions []HelperQuestion
	if raw := data[helperQuestionsKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &questions); err != nil {
			return nil, err
		}
	}
	return questions, nil
}

// SaveHelperQuestion creates or replaces durable question routing metadata.
func (s *AgentSettingsStore) SaveHelperQuestion(ctx context.Context, question HelperQuestion) error {
	question.Open = true
	return s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
		var questions []HelperQuestion
		if raw := data[helperQuestionsKey]; raw != "" {
			if err := json.Unmarshal([]byte(raw), &questions); err != nil {
				return err
			}
		}
		for i := range questions {
			if questions[i].ID == question.ID {
				if questions[i].Owner != question.Owner || questions[i].AgentID != question.AgentID {
					return ErrHelperQuestionBusy
				}
				for j, existing := range questions {
					if j != i && existing.Owner == question.Owner && existing.Open {
						return ErrHelperQuestionBusy
					}
				}
				questions[i] = question
				return encodeHelperQuestions(data, questions)
			}
		}
		for _, existing := range questions {
			if existing.Owner == question.Owner && existing.Open {
				return ErrHelperQuestionBusy
			}
		}
		questions = append(questions, question)
		if len(questions) > 200 {
			sort.Slice(questions, func(i, j int) bool { return questions[i].CreatedAt.Before(questions[j].CreatedAt) })
			questions = questions[len(questions)-200:]
		}
		return encodeHelperQuestions(data, questions)
	})
}

// CloseHelperQuestion releases the caller's open-question slot after its task
// reaches a terminal state.
func (s *AgentSettingsStore) CloseHelperQuestion(ctx context.Context, id string) error {
	return s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
		var questions []HelperQuestion
		if raw := data[helperQuestionsKey]; raw != "" {
			if err := json.Unmarshal([]byte(raw), &questions); err != nil {
				return err
			}
		}
		for i := range questions {
			if questions[i].ID == id {
				questions[i].Open = false
				break
			}
		}
		return encodeHelperQuestions(data, questions)
	})
}

func encodeHelperQuestions(data map[string]string, questions []HelperQuestion) error {
	raw, err := json.Marshal(questions)
	if err != nil {
		return err
	}
	data[helperQuestionsKey] = string(raw)
	return nil
}

// DeleteHelperQuestion removes one routing record.
func (s *AgentSettingsStore) DeleteHelperQuestion(ctx context.Context, id string) error {
	return s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
		var questions []HelperQuestion
		if raw := data[helperQuestionsKey]; raw != "" {
			if err := json.Unmarshal([]byte(raw), &questions); err != nil {
				return err
			}
		}
		kept := questions[:0]
		for _, question := range questions {
			if question.ID != id {
				kept = append(kept, question)
			}
		}
		return encodeHelperQuestions(data, kept)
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
