package instances

import (
	"errors"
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

func TestUploadFileScriptCreatesDirectoryLazily(t *testing.T) {
	if !strings.Contains(uploadFileScript, `mkdir -p "$dir"`) {
		t.Fatal("upload script must create the uploads directory on demand")
	}
	if strings.Contains(uploadFileScript, "test -d") {
		t.Fatal("upload script must not require the directory to exist before upload")
	}
}

func TestUploadFileScriptSupportsLegacyAndCurrentLayouts(t *testing.T) {
	if !strings.Contains(uploadFileScript, `[ "$dir" = /uploads ] && [ -d /uploads ]`) {
		t.Fatal("upload script must accept an existing legacy /uploads directory")
	}
	if !strings.Contains(uploadFileScript, `[ "$dir" = "$3" ]`) {
		t.Fatal("upload script must validate the current agent-specific directory")
	}
	if !strings.Contains(uploadFileScript, `printf '%s' "$dir"`) {
		t.Fatal("upload script must report the directory it used")
	}
}

func TestClassifyUploadExecError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want error
	}{
		{name: "missing environment", err: errors.New("UPLOADS_DIR_MISSING"), want: ErrUploadsUnavailable},
		{name: "mkdir ENOSPC", err: errors.New("mkdir: no space left on device"), want: ErrUploadDataFull},
		{name: "write ENOSPC", err: errors.New("cat: write error: no space left on device"), want: ErrUploadDataFull},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyUploadExecError(tc.err); !errors.Is(got, tc.want) {
				t.Fatalf("classifyUploadExecError() = %v, want %v", got, tc.want)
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
