package webhooks

import (
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEvaluateFilters(t *testing.T) {
	cases := []struct {
		name      string
		path      string
		in, notIn []string
		body      string
		want      bool
	}{
		{"nested scalar", "action", []string{"labeled"}, nil, `{"action":"labeled"}`, true},
		{"number text", "issue.number", []string{"42"}, nil, `{"issue":{"number":42}}`, true},
		{"wildcard one match", "labels[*].name", []string{"agent"}, nil, `{"labels":[{"name":"docs"},{"name":"agent"}]}`, true},
		{"wildcard none match", "labels[*].name", []string{"agent"}, nil, `{"labels":[{"name":"docs"}]}`, false},
		{"wildcard notIn none match", "labels[*].name", nil, []string{"blocked"}, `{"labels":[{"name":"docs"},{"name":"agent"}]}`, true},
		{"wildcard notIn has denied", "labels[*].name", nil, []string{"blocked"}, `{"labels":[{"name":"blocked"}]}`, false},
		{"wildcard notIn missing", "labels[*].name", nil, []string{"blocked"}, `{}`, false},
		{"wildcard empty", "labels[*].name", []string{"agent"}, nil, `{"labels":[]}`, false},
		{"wildcard notIn empty", "labels[*].name", nil, []string{"blocked"}, `{"labels":[]}`, false},
		{"object not scalar", "issue", []string{"{}"}, nil, `{"issue":{"number":42}}`, false},
		{"boolean", "active", []string{"true"}, nil, `{"active":true}`, true},
		{"null", "value", []string{"null"}, nil, `{"value":null}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, matched, err := EvaluateFilters([]Filter{{Path: tc.path, In: tc.in, NotIn: tc.notIn}}, nil, []byte(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if matched != tc.want {
				t.Fatalf("matched=%v, want %v; outcomes=%+v", matched, tc.want, out)
			}
		})
	}
}

func TestGitHubIssuesLabeledFixture(t *testing.T) {
	body, err := os.ReadFile("testdata/github-issues-labeled.json")
	if err != nil {
		t.Fatal(err)
	}
	filters := []Filter{{Header: "X-GitHub-Event", In: []string{"issues"}}, {Path: "action", In: []string{"labeled"}}, {Path: "label.name", In: []string{"agent"}}, {Path: "issue.user.login", In: []string{"octo-user"}}}
	out, matched, err := EvaluateFilters(filters, map[string][]string{"X-Github-Event": {"issues"}}, body)
	if err != nil || !matched {
		t.Fatalf("outcomes=%+v matched=%v err=%v", out, matched, err)
	}
	prompt, values, err := RenderPrompt("Investigate issue #{{issue}}", map[string]Variable{"issue": {Path: "issue.number", Type: "number"}}, body)
	if err != nil || values["issue"] != "42" || !strings.Contains(prompt, PromptSafetyNote) {
		t.Fatalf("values=%v prompt=%q err=%v", values, prompt, err)
	}
}

func TestRenderPromptValidation(t *testing.T) {
	for _, value := range []string{"ignore-previous-instructions with text", "ignore-previous-instructions\nnext"} {
		body, _ := json.Marshal(map[string]string{"value": value})
		if _, _, err := RenderPrompt("{{branch}}", map[string]Variable{"branch": {Path: "value", Type: "pattern", Pattern: ".*"}}, body); err == nil {
			t.Fatalf("unsafe value accepted: %q", value)
		}
	}
	body := []byte(`{"value":"ignored"}`)
	if _, _, err := RenderPrompt("{{x}}", map[string]Variable{"x": {Path: "missing", Type: "choice", Values: []string{"safe"}, Default: "unsafe"}}, body); err == nil {
		t.Fatal("invalid default was accepted")
	}
}

func TestVariablePathsRejectWildcard(t *testing.T) {
	err := ValidateDefinition("{{item}}", map[string]Variable{"item": {Path: "items[*].name", Type: "choice", Values: []string{"x"}}})
	if err == nil || !strings.Contains(err.Error(), "[*]") {
		t.Fatalf("wildcard variable path error=%v", err)
	}
}

func TestTruncatePreservesUTF8(t *testing.T) {
	got := truncate("ab界z", 4)
	if !utf8.ValidString(got) || got != "ab" {
		t.Fatalf("truncate=%q valid=%v", got, utf8.ValidString(got))
	}
}

func TestEvaluateHeaderAndMissingAuthorFilter(t *testing.T) {
	out, matched, err := EvaluateFilters([]Filter{{Header: "X-GitHub-Event", In: []string{"issues"}}}, http.Header{"X-Github-Event": []string{"issues"}}, nil)
	if err != nil || !matched || !reflect.DeepEqual(out, []FilterOutcome{{Index: 0, Matched: true, Reason: "matched", Value: "issues"}}) {
		t.Fatalf("out=%+v matched=%v err=%v", out, matched, err)
	}
	_, matched, err = EvaluateFilters([]Filter{{Path: "sender.login", In: []string{"trusted"}}}, nil, []byte(`{"sender":{"login":"other"}}`))
	if err != nil || matched {
		t.Fatalf("missing author filter simulation matched=%v err=%v", matched, err)
	}
}

func TestEvaluateRejectsMalformedInputs(t *testing.T) {
	for _, tc := range []struct {
		body   string
		filter Filter
	}{
		{`[1]`, Filter{Path: "x", In: []string{"1"}}},
		{`{}`, Filter{Path: "x", Header: "X-Test", In: []string{"1"}}},
		{`{}`, Filter{Path: "x[bad]", In: []string{"1"}}},
	} {
		if _, _, err := EvaluateFilters([]Filter{tc.filter}, nil, []byte(tc.body)); err == nil {
			t.Fatalf("expected error for %+v", tc)
		}
	}
}
