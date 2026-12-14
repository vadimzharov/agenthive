package webhooks

import (
	"net/http"
	"reflect"
	"testing"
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
		{"object not scalar", "issue", []string{"{}"}, nil, `{"issue":{"number":42}}`, false},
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
