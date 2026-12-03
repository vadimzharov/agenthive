package instances

import (
	"strings"
	"testing"
)

func TestSanitizeUploadName(t *testing.T) {
	cases := []struct{ input, want string }{
		{`C:\Users\alice\photo.png`, "photo.png"},
		{"../../etc/passwd", "passwd"},
		{".secret", "secret"},
		{"résumé 🐝.png", "r_sum_.png"},
		{"", "file"},
		{strings.Repeat("a", 90) + ".png", strings.Repeat("a", 76) + ".png"},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			if got := SanitizeUploadName(tc.input); got != tc.want {
				t.Fatalf("SanitizeUploadName(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestUploadsDirectory(t *testing.T) {
	cases := map[AgentType]string{
		AgentClaude:   "/home/claude/.cache/agenthive-uploads",
		AgentCodex:    "/home/codex/.cache/agenthive-uploads",
		AgentOpenCode: "/home/opencode/.local/share/opencode/agenthive-uploads",
		"unknown":     "",
	}
	for agent, want := range cases {
		if got := uploadsDirectory(agent); got != want {
			t.Errorf("uploadsDirectory(%q) = %q, want %q", agent, got, want)
		}
	}
}
