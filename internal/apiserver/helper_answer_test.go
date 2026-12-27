package apiserver

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func TestHelperAnswerRulesOnSyntheticOutputFixtures(t *testing.T) {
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
					if got := helperAnswer(agent, fixture.output, true); got != fixture.want {
						t.Fatalf("answer = %q, want %q", got, fixture.want)
					}
				})
			}
		})
	}
}

func TestHelperCodexAnswerUsesRepeatedFinalMessageAfterToolBlocks(t *testing.T) {
	output := "startup\ncodex\nexec\nfirst tool output\ncodex\nexec\nsecond tool output\ntokens used\n123\nThe final answer is here."
	if got := helperAnswer(instances.AgentCodex, output, true); got != "The final answer is here." {
		t.Fatalf("answer = %q, want repeated final message", got)
	}
}

func TestHelperCodexAnswerWithCodexLine(t *testing.T) {
	answer := "Run this in the terminal:\n\ncodex login\n\nThen restart the agent."
	for name, output := range map[string]string{
		"complete": "user\nhow?\ncodex\n" + answer + "\ntokens used\n1,234\n" + answer + "\n",
		"partial":  "user\nhow?\ncodex\n" + answer,
	} {
		t.Run(name, func(t *testing.T) {
			if got := helperCodexAnswer(output); got != answer {
				t.Errorf("answer = %q, want %q", got, answer)
			}
		})
	}
}

func TestHelperCodexAnswerOnRecordedLiveOutput(t *testing.T) {
	output, err := os.ReadFile("testdata/helper-codex-live.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := "The page describes an agent as a persistent agent or one-shot task, each running in its own Kubernetes namespace. Documentation page: “Agents and the Hive view” (`/docs/use/agents/`)."
	if got := helperAnswer(instances.AgentCodex, string(output), true); got != want {
		t.Fatalf("recorded live answer = %q, want %q", got, want)
	}
}

func TestHelperPiAnswerOnRecordedLiveOutput(t *testing.T) {
	output, err := os.ReadFile("testdata/helper-pi-live.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := "An agent is a coding environment managed by AgentHive.\n\n*Source: /docs/concepts/agents/ (Agents)*"
	if got := helperAnswer(instances.AgentType("pi"), string(output), true); got != want {
		t.Fatalf("recorded live answer = %q, want %q", got, want)
	}
}

func TestHelperClaudeAnswerOnRecordedLiveOutput(t *testing.T) {
	output, err := os.ReadFile("testdata/helper-claude-live.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := "An agent is an isolated worker running in its own Kubernetes namespace, either persistently or for a one-shot task. — **Agents and the Hive view** (/docs/use/agents/)"
	if got := helperAnswer(instances.AgentClaude, string(output), true); got != want {
		t.Fatalf("recorded live answer = %q, want %q", got, want)
	}
}

func TestHelperOpenCodeAnswerOnRecordedLiveOutput(t *testing.T) {
	output, err := os.ReadFile("testdata/helper-opencode-live.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := "An agent is an instance that runs in its own Kubernetes namespace. **Page:** “Agents and the Hive view.”"
	if got := helperAnswer(instances.AgentOpenCode, string(output), true); got != want {
		t.Fatalf("recorded live answer = %q, want %q", got, want)
	}
}

func TestHelperAnswersPreserveTokensUsedText(t *testing.T) {
	for _, agent := range []instances.AgentType{instances.AgentCodex, instances.AgentType("pi")} {
		output := "tokens used as the explanation's first words"
		if got := helperAnswer(agent, output, true); got != output {
			t.Errorf("%s answer = %q, want %q", agent, got, output)
		}
	}
}

func TestNormalizeHelperDocsMarkdownLinks(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"page", "[Tasks](/docs/use/tasks.md)", "[Tasks](/docs/use/tasks/)"},
		{"anchor", "[Capabilities](/docs/use/create-agent.md#step-3-capabilities)", "[Capabilities](/docs/use/create-agent/#step-3-capabilities)"},
		{"index", "[Overview](/docs/use/index.md#overview)", "[Overview](/docs/use/#overview)"},
		{"external", "[Guide](https://example.invalid/docs/use/tasks.md#step)", "[Guide](https://example.invalid/docs/use/tasks.md#step)"},
		{"other markdown", "[Guide](/guides/tasks.md#step)", "[Guide](/guides/tasks.md#step)"},
		{"slash after md", "[Credentials](/docs/use/credentials.md/)", "[Credentials](/docs/use/credentials/)"},
		{"bare paths", "from [/docs/use/tasks.md] and /docs/use/agents.md#list, or /docs/use/agents.md.", "from [/docs/use/tasks/] and /docs/use/agents/#list, or /docs/use/agents/."},
		{"inline code", "Fetch `/docs/use/tasks.md`", "Fetch `/docs/use/tasks.md`"},
		{"site link", "[Tasks](/docs/use/tasks/)", "[Tasks](/docs/use/tasks/)"},
		{"code fence", "```md\n[Guide](/docs/use/tasks.md)\n```", "```md\n[Guide](/docs/use/tasks.md)\n```"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeHelperDocsLinks(tc.input); got != tc.want {
				t.Fatalf("normalized = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHelperOpenCodeAnswerDropsThinkBlocksBetweenSteps(t *testing.T) {
	output := "<think>\n\n</think>\n\nLet me open the page.\n<think>\nplan\n</think>\n\n<think>\n\n</think>\n\nOpen **API keys**.\n"
	if got, want := helperAnswer(instances.AgentOpenCode, output, true), "Let me open the page.\n\nOpen **API keys**."; got != want {
		t.Fatalf("answer = %q, want %q", got, want)
	}
	inline := "Some models write `<think>` and `</think>` tags."
	if got := helperAnswer(instances.AgentOpenCode, inline, true); got != inline {
		t.Fatalf("answer = %q, want it unchanged", got)
	}
}

func TestHelperAnswerMentionsTokensUsed(t *testing.T) {
	answer := "The Metrics tab shows:\ntokens used 500\nand memory."
	if got := helperPiAnswer("<think>x</think>\n" + answer); got != answer {
		t.Errorf("pi answer = %q, want %q", got, answer)
	}
}

func TestHelperAnswerRemovesOnlyLeadingThinkBlock(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"empty block", "<think></think>Answer", "Answer"},
		{"block with text", "<think>reasoning</think>\nAnswer", "Answer"},
		{"unclosed block", "<think>reasoning", ""},
		{"no block", "Answer", "Answer"},
		{"inside code block", "```text\n<think>example\n```", "```text\n<think>example\n```"},
		{"unclosed at time limit", "<think>still reasoning", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, agent := range []instances.AgentType{instances.AgentClaude, instances.AgentCodex, instances.AgentOpenCode, instances.AgentType("pi")} {
				if got := helperAnswer(agent, tc.input, true); got != tc.want {
					t.Errorf("%s answer = %q, want %q", agent, got, tc.want)
				}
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
	started := time.Now().UTC()
	completed := started.Add(helperQuestionTimeoutSeconds * time.Second)
	if got := helperQuestionErrorCode(instances.TaskRecord{Status: "Failed", TimeoutSeconds: helperQuestionTimeoutSeconds, StartedAt: &started, CompletedAt: &completed}); got != "time_limit" {
		t.Fatalf("deadline-exceeded task code = %q", got)
	}
	if got := helperQuestionErrorCode(instances.TaskRecord{Status: "Failed", Reason: "CLI exited"}); got != "task_failed" {
		t.Fatalf("failed run code = %q", got)
	}
}

func TestHelperSessionOnlyRejectsKeysAndAgentTokens(t *testing.T) {
	s := &Server{}
	proxy := NewSharedSecretAuthenticator([]byte("test-secret"), "X-Auth", "X-User", "X-Email", "X-Groups", nil, nil)
	proxyReq := httptest.NewRequest("GET", "/api/helper", nil)
	proxyReq.Header.Set("X-Auth", "test-secret")
	proxyReq.Header.Set("X-User", "alice")
	proxyID, err := proxy.Auth(proxyReq)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		via  string
		want bool
	}{
		{"none authenticator", mustAuthVia(t, &NoneAuthenticator{}), true},
		{"local browser session", "local", true},
		{"shared-secret proxy authenticator", proxyID.Via, true},
		{"oidc browser session", "oidc", true},
		{"jwt browser session", "jwt", true},
		{"webhook", "webhook", false},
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

func mustAuthVia(t *testing.T, auth Authenticator) string {
	t.Helper()
	id, err := auth.Auth(httptest.NewRequest("GET", "/api/helper", nil))
	if err != nil {
		t.Fatal(err)
	}
	return id.Via
}

func wrapHelperOutput(agent instances.AgentType, answer string) string {
	switch agent {
	case instances.AgentCodex:
		return "startup\ncodex\n" + answer + "\ntokens used 123"
	case instances.AgentType("pi"):
		return answer
	default:
		return answer
	}
}

func TestHelperAnswerCodexUnmatchedOutputIsPreserved(t *testing.T) {
	output := strings.TrimSpace("banner\nNo expected marker was printed\n")
	if got := helperAnswer(instances.AgentCodex, output, true); got != output {
		t.Fatalf("unmatched output = %q, want complete output", got)
	}
}

func TestHelperClaudeAnswerDropsClaudeCodeWarnings(t *testing.T) {
	for _, tc := range []struct {
		name     string
		input    string
		terminal bool
		want     string
	}{
		// --- Original tests (terminal=true: finished) ---
		{
			name:     "single warning line from the issue",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\",\"query_source\":\"sdk\"}\n**Docker build** provides a BuildKit daemon.",
			terminal: true,
			want:     "**Docker build** provides a BuildKit daemon.",
		},
		{
			name:     "two warning lines",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\n[claude-code:warning] something\nThe real answer.",
			terminal: true,
			want:     "The real answer.",
		},
		{
			name:     "blank lines between warnings and answer",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\n\n\nThe answer after blanks.",
			terminal: true,
			want:     "The answer after blanks.",
		},
		{
			name:     "leading think block after warnings — helperClaudeAnswer preserves it",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\n<think>reasoning</think>\nThe answer after think.",
			terminal: true,
			want:     "<think>reasoning</think>\nThe answer after think.",
		},
		{
			name:     "claude-code text later in the answer stays",
			input:    "The answer mentions [claude-code:foo] in the middle.",
			terminal: true,
			want:     "The answer mentions [claude-code:foo] in the middle.",
		},
		{
			name:     "only warnings — finished, full output shown",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\n[claude-code:warning] another",
			terminal: true,
			want:     "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\n[claude-code:warning] another",
		},
		{
			name:     "incomplete warning line at end — finished, warning stripped, last line kept",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\n[claude-co",
			terminal: true,
			want:     "[claude-co",
		},
		{
			name:     "no warnings — byte for byte the same",
			input:    "A normal answer with no warnings at all.",
			terminal: true,
			want:     "A normal answer with no warnings at all.",
		},
		{
			name:     "warning then answer then warning text in code block",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\nHere is the answer.\n\n```\n[claude-code:example]\n```",
			terminal: true,
			want:     "Here is the answer.\n\n```\n[claude-code:example]\n```",
		},

		// --- Reviewer point 1: running vs finished with only warnings ---
		{
			name:     "only warnings — running, empty answer",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\n[claude-code:warning] another",
			terminal: false,
			want:     "",
		},
		{
			name:     "only warnings — running with answer started, answer shown",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\nThe answer so far.",
			terminal: false,
			want:     "The answer so far.",
		},

		// --- Reviewer point 2: incomplete last line — only when running and only warnings before ---
		{
			name:     "incomplete last line — running, only warnings before, hidden",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\n[claude-co",
			terminal: false,
			want:     "",
		},
		{
			name:     "incomplete last line — running, answer already started, last line preserved",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\nReal answer.\n[claude-co",
			terminal: false,
			want:     "Real answer.\n[claude-co",
		},
		{
			name:     "incomplete last line — finished, answer already started, shown",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\nReal answer.\n[claude-co",
			terminal: true,
			want:     "Real answer.\n[claude-co",
		},
		// --- Reviewer point 2: shorter prefixes ---
		{
			name:     "short prefix [ — running, only warnings, hidden",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\n[",
			terminal: false,
			want:     "",
		},
		{
			name:     "short prefix [cl — running, only warnings, hidden",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\n[cl",
			terminal: false,
			want:     "",
		},
		{
			name:     "short prefix [claude- — running, only warnings, hidden",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\n[claude-",
			terminal: false,
			want:     "",
		},

		// --- Reviewer point 2: answer whose last line starts with [claude-code: ---
		{
			name:     "answer last line starts with [claude-code: — finished, preserved",
			input:    "Here is the answer.\n\n[claude-code:example] in the answer.",
			terminal: true,
			want:     "Here is the answer.\n\n[claude-code:example] in the answer.",
		},
		{
			name:     "answer last line starts with [claude-code: — running, preserved",
			input:    "Here is the answer.\n\n[claude-code:example] in the answer.",
			terminal: false,
			want:     "Here is the answer.\n\n[claude-code:example] in the answer.",
		},

		// --- Reviewer point 3: \r\n line endings preserved in answer ---
		{
			name:     "answer with \\r\\n line endings preserved",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\r\nThe answer\r\nwith CRLF endings.",
			terminal: true,
			want:     "The answer\r\nwith CRLF endings.",
		},
		{
			name:     "answer with \\r\\n line endings preserved — running",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\r\nThe answer\r\nwith CRLF endings.",
			terminal: false,
			want:     "The answer\r\nwith CRLF endings.",
		},
		{
			name:     "warning line with \\r — only-warnings fallback trims trailing whitespace (existing behavior)",
			input:    "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}\r\n",
			terminal: true,
			want:     "[claude-code:unrecognized_model] {\"model\":\"hybrid\"}",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := helperClaudeAnswer(tc.input, tc.terminal)
			if got != tc.want {
				t.Fatalf("answer = %q, want %q", got, tc.want)
			}
		})
	}
}
