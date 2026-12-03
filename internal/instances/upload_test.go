package instances

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestUploadDestinationCommandUsesPositionalArguments(t *testing.T) {
	cmd := uploadDestinationCommand("/workspace", "repo/test data", "name; touch /tmp/pwned", true, 123)
	if len(cmd) != 9 || cmd[0] != "/bin/sh" || cmd[1] != "-c" || cmd[3] != "sh" {
		t.Fatalf("unexpected command layout: %#v", cmd)
	}
	if !strings.Contains(cmd[2], "root=$1; sub=$2; name=$3; overwrite=$4; size=$5") {
		t.Fatalf("script does not assign positional args: %s", cmd[2])
	}
	if strings.Contains(cmd[2], "/workspace") || strings.Contains(cmd[2], "repo/test data") || strings.Contains(cmd[2], "name; touch") {
		t.Fatalf("user path/name was interpolated into script: %s", cmd[2])
	}
	if cmd[4] != "/workspace" || cmd[5] != "repo/test data" || cmd[6] != "name; touch /tmp/pwned" || cmd[7] != "true" || cmd[8] != strconv.FormatInt(123, 10) {
		t.Fatalf("positional args are wrong: %#v", cmd[4:])
	}
}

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
