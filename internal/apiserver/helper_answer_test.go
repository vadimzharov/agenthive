package apiserver

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func TestHelperAnswerRulesOnRecordedOutputFixtures(t *testing.T) {
	types := []instances.AgentType{instances.AgentClaude, instances.AgentCodex, instances.AgentOpenCode, instances.AgentType("pi")}
	for _, agent := range types {
		t.Run(string(agent), func(t *testing.T) {
			fixtures := []struct {
				name, output, want string
			}{
				{"normal", wrapHelperOutput(agent, "Here is the answer."), "Here is the answer."},
				{"follow-up", wrapHelperOutput(agent, "The follow-up answer is yes."), "The follow-up answer is yes."},
				{"time-limit-partial", wrapHelperOutput(agent, "The partial answer is"), "The partial answer is"},
				{"failed", wrapHelperOutput(agent, "Error: request failed"), "Error: request failed"},
				{"no-rule-match", "Unrecognized CLI framing\nshow all of this", "Unrecognized CLI framing\nshow all of this"},
			}
			for _, fixture := range fixtures {
				t.Run(fixture.name, func(t *testing.T) {
					if got := helperAnswer(agent, fixture.output); got != fixture.want {
						t.Fatalf("answer = %q, want %q", got, fixture.want)
					}
				})
			}
		})
	}
}

func TestHelperQuestionErrorsAndTimeLimit(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{fmt.Errorf("%w: task queue is full", instances.ErrTaskConflict), 429, "queue_full"},
		{fmt.Errorf("%w: agent is not Running", instances.ErrTaskConflict), 409, "helper_busy"},
		{fmt.Errorf("%w: invalid", instances.ErrTaskInvalid), 400, "invalid_question"},
		{errors.New("temporary error"), 503, "helper_unavailable"},
	} {
		status, code := helperTaskStartError(tc.err)
		if status != tc.status || code != tc.code {
			t.Errorf("helperTaskStartError(%v) = (%d, %q), want (%d, %q)", tc.err, status, code, tc.status, tc.code)
		}
	}
	if got := helperQuestionErrorCode(instances.TaskRecord{Status: "Failed", Reason: "timed out"}); got != "time_limit" {
		t.Fatalf("time limit code = %q", got)
	}
	if got := helperQuestionErrorCode(instances.TaskRecord{Status: "Failed", Reason: "CLI exited"}); got != "task_failed" {
		t.Fatalf("failed run code = %q", got)
	}
}

func TestHelperSessionOnlyRejectsKeysAndAgentTokens(t *testing.T) {
	s := &Server{}
	for _, tc := range []struct {
		name string
		via  string
		want bool
	}{
		{"local browser session", "local", true},
		{"proxy browser session", "proxy", true},
		{"api key", "api-key", false},
		{"agent token", "proxy-token", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/api/helper", nil)
			req = req.WithContext(withIdentity(req.Context(), Identity{Via: tc.via}, "user"))
			rec := httptest.NewRecorder()
			if got := s.helperSessionOnly(rec, req); got != tc.want {
				t.Fatalf("allowed = %v, want %v", got, tc.want)
			}
			if !tc.want && rec.Code != 403 {
				t.Fatalf("denied status = %d, want 403", rec.Code)
			}
		})
	}
}

func wrapHelperOutput(agent instances.AgentType, answer string) string {
	switch agent {
	case instances.AgentCodex:
		return "startup\ncodex\n" + answer + "\ntokens used 123"
	case instances.AgentType("pi"):
		return answer + "\ntokens used 123"
	default:
		return answer
	}
}

func TestHelperAnswerCodexUnmatchedOutputIsPreserved(t *testing.T) {
	output := strings.TrimSpace("banner\nNo expected marker was printed\n")
	if got := helperAnswer(instances.AgentCodex, output); got != output {
		t.Fatalf("unmatched output = %q, want complete output", got)
	}
}
