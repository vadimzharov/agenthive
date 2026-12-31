package instances

import (
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

func TestValidateKeepHomeFolders(t *testing.T) {
	definition := &v1alpha1.AgentDefinitionSpec{
		User:  v1alpha1.AgentUserSpec{Home: "/home/agent"},
		Paths: v1alpha1.AgentPathsSpec{Config: "/home/agent/.config/claude", Data: "/home/agent/.cache", Uploads: "/home/agent/.uploads", Skills: "/home/agent/.agents/skills"},
	}
	tests := []struct {
		name    string
		folders []string
		mode    string
		wantErr string
	}{
		{"empty", nil, "persistent", ""},
		{"ready made parent paths", []string{".config", ".local"}, "persistent", ""},
		{"custom folders", []string{".aws", ".npm-global", ".foo/bar"}, "persistent", ""},
		{"absolute", []string{"/tmp"}, "persistent", "keepHomeFolders"},
		{"tilde", []string{"~/.foo"}, "persistent", "keepHomeFolders"},
		{"dot segment", []string{".foo/../bar"}, "persistent", "keepHomeFolders"},
		{"empty segment", []string{".foo//bar"}, "persistent", "keepHomeFolders"},
		{"trailing slash", []string{".foo/"}, "persistent", "keepHomeFolders"},
		{"bad character", []string{".foo!"}, "persistent", "keepHomeFolders"},
		{"too long", []string{strings.Repeat("a", 201)}, "persistent", "keepHomeFolders"},
		{"duplicate", []string{".foo", ".foo"}, "persistent", "keepHomeFolders"},
		{"overlap", []string{".foo", ".foo/bar"}, "persistent", "keepHomeFolders"},
		{"managed equal", []string{".cache"}, "persistent", "keepHomeFolders"},
		{"managed child", []string{".agents/skills"}, "persistent", "keepHomeFolders"},
		{"managed parent", []string{".agents/custom"}, "persistent", "keepHomeFolders"},
		{"ready-made managed parent", []string{".config"}, "persistent", ""},
		{"custom limit", []string{".a", ".b", ".c", ".d", ".e"}, "persistent", "keepHomeFolders"},
		{"task agent", []string{".config"}, "task", "persistent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateKeepHomeFolders(tt.folders, tt.mode, definition)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want substring %q", err, tt.wantErr)
			}
		})
	}
}

func TestKeepHomeFoldersSkillNote(t *testing.T) {
	got := keepHomeFoldersSkillNote(StoredSpec{Mode: "persistent", KeepHomeFolders: []string{".local", ".config"}}, "/home/agent")
	for _, want := range []string{"/home/agent/.config", "/home/agent/.local", "All other files under your home directory are lost"} {
		if !strings.Contains(got, want) {
			t.Errorf("skill note missing %q: %s", want, got)
		}
	}
	if strings.Index(got, "/home/agent/.config") > strings.Index(got, "/home/agent/.local") {
		t.Errorf("skill note paths are not stable sorted: %s", got)
	}
	task := keepHomeFoldersSkillNote(StoredSpec{Mode: "task"}, "/home/agent")
	if !strings.Contains(task, "deleted when the task pod ends") {
		t.Errorf("task note does not describe temporary home: %s", task)
	}
}
