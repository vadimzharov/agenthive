package apiserver

import (
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func TestResolveUploadDestination(t *testing.T) {
	for _, agent := range instances.AllAgentTypes() {
		for _, tc := range []struct{ dest, want string }{{"uploads", "/uploads"}, {"workspace", "/workspace"}, {"tmp", "/tmp"}, {"config", instances.ConfigHomePathFor(agent)}} {
			subpath := "repo/testdata"
			if tc.dest == "uploads" {
				subpath = ""
			}
			root, sub, err := resolveUploadDestination(agent, tc.dest, subpath)
			if err != nil || root != tc.want || sub != subpath {
				t.Errorf("agent=%s dest=%s: got %q %q %v", agent, tc.dest, root, sub, err)
			}
		}
	}
	for _, sub := range []string{"../x", "/etc", "a/../../b", ".git/hooks", "nested/.gitconfig/secret", strings.Repeat("x", 201), strings.Repeat("x/", 10) + "last"} {
		if _, _, err := resolveUploadDestination(instances.AgentClaude, "workspace", sub); err == nil {
			t.Errorf("subpath %q accepted", sub)
		}
	}
	if _, _, err := resolveUploadDestination(instances.AgentClaude, "uploads", "nested"); err == nil {
		t.Fatal("uploads subpath accepted")
	}
	if _, _, err := resolveUploadDestination(instances.AgentClaude, "unknown", ""); err == nil {
		t.Fatal("unknown destination accepted")
	}
}

func TestParseMaxUploadBytes(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int64
		fail bool
	}{{"", 50 << 20, false}, {"5Mi", 5 << 20, false}, {"0", 0, true}, {"nonsense", 0, true}} {
		got, err := ParseMaxUploadBytes(tc.raw)
		if (err != nil) != tc.fail || (!tc.fail && got != tc.want) {
			t.Errorf("ParseMaxUploadBytes(%q) = %d, %v", tc.raw, got, err)
		}
	}
}
