package instances

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func makePod(containerName string, mounts []string) *corev1.Pod {
	return &corev1.Pod{
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{
				Name: containerName,
				VolumeMounts: func() []corev1.VolumeMount {
					vms := make([]corev1.VolumeMount, len(mounts))
					for i, m := range mounts {
						vms[i] = corev1.VolumeMount{MountPath: m}
					}
					return vms
				}(),
			}},
		},
	}
}

func sortedExcludes(excludes []string) []string {
	s := make([]string, len(excludes))
	copy(s, excludes)
	sort.Strings(s)
	return s
}

func TestBuildTarExcludes_OpencodeWithOverlay(t *testing.T) {
	// Simulates an opencode instance with fleet-managed opencode.json
	// subPath overlay and skills ConfigMaps.
	pod := makePod("opencode", []string{
		"/opt/agent-tools",
		"/home/opencode/.config/opencode",
		"/home/opencode/.local/share/opencode",
		"/workspace",
		"/home/opencode/.config/opencode/skills/buildkitd",
		"/home/opencode/.config/opencode/skills/k8s-sandbox",
		"/home/opencode/.config/opencode/opencode.json",
		"/var/run/secrets/kubernetes.io/serviceaccount",
	})

	excludes := buildTarExcludes(pod, "opencode", "/home/opencode/.config/opencode",
		[]string{"./node_modules", "./lost+found"})

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{
		"./node_modules",
		"./lost+found",
		"./skills/buildkitd",
		"./skills/k8s-sandbox",
		"./opencode.json",
	})

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("excludes[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBuildTarExcludes_OpencodeNoOverlay(t *testing.T) {
	// Simulates an opencode instance without fleet-managed opencode.json
	// overlay -- user-authored config should be kept.
	pod := makePod("opencode", []string{
		"/opt/agent-tools",
		"/home/opencode/.config/opencode",
		"/home/opencode/.local/share/opencode",
		"/workspace",
		"/home/opencode/.config/opencode/skills/browser",
		"/var/run/secrets/kubernetes.io/serviceaccount",
	})

	excludes := buildTarExcludes(pod, "opencode", "/home/opencode/.config/opencode",
		[]string{"./node_modules", "./lost+found"})

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{
		"./node_modules",
		"./lost+found",
		"./skills/browser",
	})

	// opencode.json must NOT be in the excludes
	for _, e := range excludes {
		if e == "./opencode.json" {
			t.Error("opencode.json should not be excluded when overlay is not active")
		}
	}

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("excludes[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBuildTarExcludes_Claude(t *testing.T) {
	// Claude has skills mounts but no config.toml overlay.
	pod := makePod("agent", []string{
		"/opt/agent-tools",
		"/home/claude/.claude",
		"/home/claude/.cache",
		"/workspace",
		"/home/claude/.claude/skills/buildkitd",
		"/home/claude/.claude/skills/registry",
		"/var/run/secrets/kubernetes.io/serviceaccount",
	})

	excludes := buildTarExcludes(pod, "agent", "/home/claude/.claude",
		[]string{"./lost+found"})

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{
		"./lost+found",
		"./skills/buildkitd",
		"./skills/registry",
	})

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("excludes[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBuildTarExcludes_CodexWithSystemConfig(t *testing.T) {
	// Codex skill mounts are at ~/.agents/skills/<name> (OUTSIDE configHomePath
	// ~/.codex), so they are NOT excluded from the tar. The config PVC subPath
	// mount at ~/.agents/skills (agents-skills) is also outside configHomePath.
	// /etc/codex/config.toml is also outside, so not excluded.
	pod := makePod("agent", []string{
		"/opt/agent-tools",
		"/home/codex/.codex",
		"/home/codex/.cache",
		"/workspace",
		"/home/codex/.agents/skills",
		"/home/codex/.agents/skills/buildkitd",
		"/etc/codex/config.toml",
		"/var/run/secrets/kubernetes.io/serviceaccount",
	})

	excludes := buildTarExcludes(pod, "agent", "/home/codex/.codex",
		[]string{"./lost+found"})

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{
		"./lost+found",
	})

	for _, exclude := range excludes {
		if exclude == "./config.toml" {
			t.Error("config.toml should not be excluded when the system config is outside the config PVC")
		}
	}

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("excludes[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBuildTarExcludes_WrongContainer(t *testing.T) {
	// When the container isn't found, only static excludes are returned.
	pod := makePod("agent", []string{
		"/home/claude/.claude/skills/buildkitd",
	})

	excludes := buildTarExcludes(pod, "nonexistent", "/home/claude/.claude",
		[]string{"./lost+found"})

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{"./lost+found"})

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
}

func TestBuildTarExcludes_NoMounts(t *testing.T) {
	// Pod with no volumeMounts under configHomePath.
	pod := makePod("opencode", []string{
		"/opt/agent-tools",
		"/home/opencode/.config/opencode",
		"/home/opencode/.local/share/opencode",
		"/workspace",
	})

	excludes := buildTarExcludes(pod, "opencode", "/home/opencode/.config/opencode",
		[]string{"./node_modules", "./lost+found"})

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{"./node_modules", "./lost+found"})

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
}

func TestBuildTarExcludes_SiblingMountNotExcluded(t *testing.T) {
	// Mounts at the same level as configHomePath (or siblings) must not be excluded.
	pod := makePod("opencode", []string{
		"/home/opencode/.config/opencode",
		"/home/opencode/.local/share/opencode",
		"/home/opencode/.config/opencode/skills/browser",
	})

	excludes := buildTarExcludes(pod, "opencode", "/home/opencode/.config/opencode",
		nil)

	// Only skills/browser should be excluded, not .local/share/opencode
	for _, e := range excludes {
		if e == "./.local/share/opencode" || e == "./local/share/opencode" {
			t.Errorf("sibling mount should not be excluded: %q", e)
		}
	}

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{"./skills/browser"})

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
}

func TestConfigSaveErrorAddsPermissionHint(t *testing.T) {
	got := configSaveError(fmt.Errorf("writing tarball: tar failed (stderr: /config/session.key: Permission denied)"))
	if !strings.Contains(got.Error(), "files left by an older AgentHive may be unreadable to the agent user; Update and Restart the agent so fsGroup re-applies group permissions, then retry") {
		t.Fatalf("got %q, want permission-denied hint", got)
	}
}

func TestConfigSaveErrorWithoutPermissionFailureIsUnchanged(t *testing.T) {
	original := errors.New("tar failed (stderr: disk full)")
	if got := configSaveError(original); got != original {
		t.Fatalf("got %v, want original error %v", got, original)
	}
}

func TestBuildConfigSaveCommand(t *testing.T) {
	testCases := []struct {
		agentType AgentType
		excludes  []string
		want      []string
	}{
		{
			agentType: AgentOpenCode,
			excludes:  []string{"./lost+found", "./node_modules", "./skills"},
			want:      []string{"tar", "czf", "-", "--exclude=./lost+found", "--exclude=./node_modules", "--exclude=./skills", "-C", "/home/opencode/.config/opencode", "."},
		},
		{
			agentType: AgentClaude,
			excludes:  []string{"./lost+found", "./skills"},
			want:      []string{"tar", "czf", "-", "--exclude=./lost+found", "--exclude=./skills", "-C", "/home/claude/.claude", "."},
		},
		{
			agentType: AgentCodex,
			excludes:  []string{"./lost+found"},
			want:      []string{"tar", "czf", "-", "--exclude=./lost+found", "-C", "/home/codex/.codex", "."},
		},
	}

	for _, tc := range testCases {
		t.Run(string(tc.agentType), func(t *testing.T) {
			got := buildConfigSaveCommand(agentProfiles[tc.agentType], tc.excludes)
			if len(got) != len(tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("got %q, want %q", got, tc.want)
				}
			}
		})
	}
}
