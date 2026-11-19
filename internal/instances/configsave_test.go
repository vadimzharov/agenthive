package instances

import (
	"sort"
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

// TestBuildConfigSaveCommand_RunsAsConfigOwner guards issue #41: the tar
// must run as the agent's own user (root in the container lacks
// DAC_OVERRIDE and can't read the agent's 0600 files).
func TestBuildConfigSaveCommand_RunsAsConfigOwner(t *testing.T) {
	got := buildConfigSaveCommand(agentProfiles[AgentClaude], []string{"./lost+found", "./skills"})
	want := []string{"su-exec", "claude", "tar", "czf", "-", "--exclude=./lost+found", "--exclude=./skills", "-C", "/home/claude/.claude", "."}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

// Every agent type that supports save must name the user to su-exec to.
func TestAgentProfiles_ConfigOwnerSetWhenSaveSupported(t *testing.T) {
	for typ, p := range agentProfiles {
		if p.ConfigHomePath != "" && p.ConfigOwner == "" {
			t.Errorf("%s: ConfigHomePath set but ConfigOwner empty", typ)
		}
	}
}
