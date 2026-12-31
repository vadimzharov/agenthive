package instances

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCodexSkillStubs runs the real _remove_stale_skill_stubs shell function
// extracted from the codex seed definition's setup between the marker comments,
// against a temp directory with skill stubs.

func TestCodexSkillStubs(t *testing.T) {
	script, err := extractSkillStubScript()
	if err != nil {
		t.Fatalf("extract skill stub script: %v", err)
	}

	t.Run("removes empty stubs, keeps content and non-SKILL.md files", func(t *testing.T) {
		dir := t.TempDir()
		skillsDir := filepath.Join(dir, "skills")

		// Skill with empty SKILL.md (stale stub) — should be removed.
		emptyDir := filepath.Join(skillsDir, "telegram")
		os.MkdirAll(emptyDir, 0755)
		os.WriteFile(filepath.Join(emptyDir, "SKILL.md"), nil, 0644)

		// Skill with content — should be kept.
		contentDir := filepath.Join(skillsDir, "custom")
		os.MkdirAll(contentDir, 0755)
		os.WriteFile(filepath.Join(contentDir, "SKILL.md"), []byte("# Custom Skill"), 0644)

		// Skill folder without SKILL.md — should be left alone.
		emptySkillDir := filepath.Join(skillsDir, "placeholder")
		os.MkdirAll(emptySkillDir, 0755)

		runSkillStubs(t, skillsDir, script)

		// Empty stub should be removed.
		assertFileNotExists(t, filepath.Join(emptyDir, "SKILL.md"), "empty SKILL.md stub should be removed")

		// Content file should remain unchanged.
		content := readFile(t, filepath.Join(contentDir, "SKILL.md"))
		if content != "# Custom Skill" {
			t.Fatalf("SKILL.md with content was modified: got %q", content)
		}

		// Folder without SKILL.md should still exist.
		assertFileExists(t, emptySkillDir, "folder without SKILL.md should exist")
	})

	t.Run("failing rm does not stop the script", func(t *testing.T) {
		// This test uses a fake rm that always fails to verify the || true
		// guard. File modes don't work for this test because CI may run as
		// root, which bypasses permission checks.
		// Without the fix (rm -f without || true), this test fails because
		// set -e causes the script to exit on the failed rm.
		dir := t.TempDir()
		skillsDir := filepath.Join(dir, "skills")

		stubDir := filepath.Join(skillsDir, "telegram")
		os.MkdirAll(stubDir, 0755)
		os.WriteFile(filepath.Join(stubDir, "SKILL.md"), nil, 0644)

		// Define rm as a no-op function that always fails, then run the
		// extracted script. The script must continue past the failed rm.
		wrapper := "rm() { return 1; }\n" + script
		wrapper += `_remove_stale_skill_stubs "` + skillsDir + `"` + "\n"
		wrapper += "echo SKILL_STUBS_DONE\n"

		cmd := exec.Command("sh", "-eu", "-c", wrapper) // the entrypoint sources it under set -eu
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("skill stubs script failed (|| true guard missing?): %v\n%s", err, out)
		}
		if !strings.Contains(string(out), "SKILL_STUBS_DONE") {
			t.Fatalf("script did not continue past failed rm: %s", out)
		}
	})

	t.Run("empty skills folder is no-op", func(t *testing.T) {
		dir := t.TempDir()
		skillsDir := filepath.Join(dir, "skills")
		os.MkdirAll(skillsDir, 0755)

		runSkillStubs(t, skillsDir, script)
		// Should not error.
	})

	t.Run("missing skills folder is no-op", func(t *testing.T) {
		dir := t.TempDir()
		skillsDir := filepath.Join(dir, "skills")
		// Do not create the directory.

		runSkillStubs(t, skillsDir, script)
		// Should not error.
	})
}

func extractSkillStubScript() (string, error) {
	setup, err := seedSetup(AgentCodex)
	if err != nil {
		return "", err
	}
	data := []byte(setup)

	lines := strings.Split(string(data), "\n")
	var buf strings.Builder
	capturing := false
	for _, line := range lines {
		if strings.Contains(line, "AGENTHIVE_CODEX_SKILL_STUBS_START") {
			capturing = true
			continue
		}
		if strings.Contains(line, "AGENTHIVE_CODEX_SKILL_STUBS_END") {
			break
		}
		if capturing {
			buf.WriteString(line)
			buf.WriteString("\n")
		}
	}
	return buf.String(), nil
}

func runSkillStubs(t *testing.T, skillsDir, script string) {
	t.Helper()
	wrapper := script + "\n_remove_stale_skill_stubs " + skillsDir + "\n"
	cmd := exec.Command("sh", "-eu", "-c", wrapper) // the entrypoint sources it under set -eu
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("skill stubs failed: %v\n%s", err, out)
	}
}
