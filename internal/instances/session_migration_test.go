package instances

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSessionMigration runs the real _migrate_claude_sessions shell function
// extracted from the claude seed definition's setup between the marker comments, against a
// temp directory with HOME/CLAUDE_CONFIG_DIR pointed there.  It covers:
//
//  1. No record, sessions in "-" → moved to "-workspace" (pre-v0.2.0 case)
//  2. Record /workspace, now /workspace/x → moved
//  3. Back to /workspace → moved back, no duplicates
//  4. Same workdir twice → no-op
//  5. Name collision → both kept
//  6. <id>/ dirs and memory/ move along

func TestSessionMigration(t *testing.T) {
	// Extract the migration function from the entrypoint.
	script, err := extractMigrationScript()
	if err != nil {
		t.Fatalf("extract migration script: %v", err)
	}

	t.Run("pre-v0.2.0 migration from root to workspace", func(t *testing.T) {
		dir := setupTestDir(t)
		// Create a session in the pre-v0.2.0 folder (slug "-")
		oldProj := filepath.Join(dir, "projects", "-")
		os.MkdirAll(oldProj, 0755)
		writeFile(t, filepath.Join(oldProj, "session1.jsonl"), "transcript-data")

		// Run migration with AGENT_WORKDIR=/workspace (slug "-workspace")
		runMigration(t, dir, "/workspace", script)

		// Session should be moved to new folder
		newProj := filepath.Join(dir, "projects", "-workspace")
		assertFileExists(t, filepath.Join(newProj, "session1.jsonl"), "session should be moved")
		assertFileNotExists(t, filepath.Join(oldProj, "session1.jsonl"), "session should not remain in old folder")

		// Record file should exist
		assertFileExists(t, filepath.Join(dir, ".agenthive-last-workdir"), "record file should exist")
		content := readFile(t, filepath.Join(dir, ".agenthive-last-workdir"))
		if content != "/workspace" {
			t.Fatalf("record file content: got %q, want /workspace", content)
		}
	})

	t.Run("migration from /workspace to /workspace/myrepo", func(t *testing.T) {
		dir := setupTestDir(t)
		// Pre-populate with a session in /workspace folder
		proj := filepath.Join(dir, "projects", "-workspace")
		os.MkdirAll(proj, 0755)
		writeFile(t, filepath.Join(proj, "session1.jsonl"), "transcript-data")
		// Set record to /workspace
		writeFile(t, filepath.Join(dir, ".agenthive-last-workdir"), "/workspace")

		// Run migration with AGENT_WORKDIR=/workspace/myrepo
		runMigration(t, dir, "/workspace/myrepo", script)

		// Session should be moved
		newProj := filepath.Join(dir, "projects", "-workspace-myrepo")
		assertFileExists(t, filepath.Join(newProj, "session1.jsonl"), "session should be moved")
		assertFileNotExists(t, filepath.Join(proj, "session1.jsonl"), "session should not remain")
	})

	t.Run("migration back to /workspace, no duplicates", func(t *testing.T) {
		dir := setupTestDir(t)
		// Sessions in /workspace/myrepo folder
		proj := filepath.Join(dir, "projects", "-workspace-myrepo")
		os.MkdirAll(proj, 0755)
		writeFile(t, filepath.Join(proj, "session1.jsonl"), "data1")
		writeFile(t, filepath.Join(proj, "session2.jsonl"), "data2")
		// Set record to /workspace/myrepo
		writeFile(t, filepath.Join(dir, ".agenthive-last-workdir"), "/workspace/myrepo")

		// Run migration with AGENT_WORKDIR=/workspace
		runMigration(t, dir, "/workspace", script)

		// Sessions should be moved back
		newProj := filepath.Join(dir, "projects", "-workspace")
		assertFileExists(t, filepath.Join(newProj, "session1.jsonl"), "session1 should be moved back")
		assertFileExists(t, filepath.Join(newProj, "session2.jsonl"), "session2 should be moved back")

		// Count files to ensure no duplicates
		files, _ := os.ReadDir(newProj)
		if len(files) != 2 {
			t.Fatalf("expected 2 files, got %d: %v", len(files), files)
		}
	})

	t.Run("same workdir twice is no-op", func(t *testing.T) {
		dir := setupTestDir(t)
		proj := filepath.Join(dir, "projects", "-workspace")
		os.MkdirAll(proj, 0755)
		writeFile(t, filepath.Join(proj, "session1.jsonl"), "data1")
		writeFile(t, filepath.Join(dir, ".agenthive-last-workdir"), "/workspace")

		// Run migration with same workdir
		runMigration(t, dir, "/workspace", script)

		// Should be unchanged
		files, _ := os.ReadDir(proj)
		if len(files) != 1 {
			t.Fatalf("expected 1 file, got %d", len(files))
		}
	})

	t.Run("name collision keeps both", func(t *testing.T) {
		dir := setupTestDir(t)
		// Sessions in both old and new folders
		oldProj := filepath.Join(dir, "projects", "-workspace")
		newProj := filepath.Join(dir, "projects", "-workspace-myrepo")
		os.MkdirAll(oldProj, 0755)
		os.MkdirAll(newProj, 0755)
		writeFile(t, filepath.Join(oldProj, "session1.jsonl"), "old-data")
		writeFile(t, filepath.Join(newProj, "session1.jsonl"), "new-data")
		writeFile(t, filepath.Join(oldProj, "session2.jsonl"), "old-data2")
		writeFile(t, filepath.Join(dir, ".agenthive-last-workdir"), "/workspace")

		// Run migration
		runMigration(t, dir, "/workspace/myrepo", script)

		// session1 exists in both → both kept
		content := readFile(t, filepath.Join(newProj, "session1.jsonl"))
		if content != "new-data" {
			t.Fatalf("collision: target file should be unchanged, got %q", content)
		}
		// session2 should be moved
		assertFileExists(t, filepath.Join(newProj, "session2.jsonl"), "session2 should be moved")
		assertFileNotExists(t, filepath.Join(oldProj, "session2.jsonl"), "session2 should not remain in old")

		files, _ := os.ReadDir(newProj)
		if len(files) != 2 {
			t.Fatalf("expected 2 files in new folder, got %d", len(files))
		}
	})

	t.Run("subdirectories and memory move along", func(t *testing.T) {
		dir := setupTestDir(t)
		oldProj := filepath.Join(dir, "projects", "-workspace")
		os.MkdirAll(oldProj, 0755)
		writeFile(t, filepath.Join(oldProj, "session1.jsonl"), "data")
		// Create session subdirectory with subagent transcript
		subDir := filepath.Join(oldProj, "session1")
		os.MkdirAll(subDir, 0755)
		writeFile(t, filepath.Join(subDir, "subagent.jsonl"), "subagent-data")
		// Create memory directory
		memDir := filepath.Join(oldProj, "memory")
		os.MkdirAll(memDir, 0755)
		writeFile(t, filepath.Join(memDir, "memory.jsonl"), "memory-data")

		writeFile(t, filepath.Join(dir, ".agenthive-last-workdir"), "/workspace")
		runMigration(t, dir, "/workspace/myrepo", script)

		newProj := filepath.Join(dir, "projects", "-workspace-myrepo")
		assertFileExists(t, filepath.Join(newProj, "session1.jsonl"), "session should be moved")
		assertFileExists(t, filepath.Join(newProj, "session1", "subagent.jsonl"), "subdir should be moved")
		assertFileExists(t, filepath.Join(newProj, "memory", "memory.jsonl"), "memory should be moved")
	})
}

func TestClaudeJSONMigration(t *testing.T) {
	script, err := extractClaudeJSONMigrationScript()
	if err != nil {
		t.Fatalf("extract claude json migration script: %v", err)
	}

	t.Run("restores newest qualifying backup and marks migration", func(t *testing.T) {
		dir := t.TempDir()
		backups := filepath.Join(dir, "backups")
		writeFile(t, filepath.Join(backups, ".claude.json.backup.100"), strings.Repeat("s", 500))
		writeFile(t, filepath.Join(backups, ".claude.json.backup.200"), strings.Repeat("o", 2048))
		writeFile(t, filepath.Join(backups, ".claude.json.backup.300"), strings.Repeat("n", 3072))

		runClaudeJSONMigration(t, dir, "", script)

		if got := readFile(t, filepath.Join(dir, ".claude.json")); got != strings.Repeat("n", 3072) {
			t.Fatal("migration did not restore the newest qualifying backup")
		}
		assertFileExists(t, filepath.Join(dir, ".agenthive-claude-json-migrated"), "marker should exist")
	})

	t.Run("marker prevents restoring after deliberate deletion", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, ".agenthive-claude-json-migrated"), "")
		writeFile(t, filepath.Join(dir, "backups", ".claude.json.backup.300"), strings.Repeat("b", 3072))

		runClaudeJSONMigration(t, dir, "", script)

		assertFileNotExists(t, filepath.Join(dir, ".claude.json"), "deleted config should remain absent")
	})

	t.Run("existing config is unchanged and marked", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, ".claude.json"), "existing")
		writeFile(t, filepath.Join(dir, "backups", ".claude.json.backup.300"), strings.Repeat("b", 3072))

		runClaudeJSONMigration(t, dir, "", script)

		if got := readFile(t, filepath.Join(dir, ".claude.json")); got != "existing" {
			t.Fatalf("config changed: got %q", got)
		}
		assertFileExists(t, filepath.Join(dir, ".agenthive-claude-json-migrated"), "marker should exist")
	})

	t.Run("no backups creates marker without config", func(t *testing.T) {
		dir := t.TempDir()

		runClaudeJSONMigration(t, dir, "", script)

		assertFileNotExists(t, filepath.Join(dir, ".claude.json"), "config should remain absent")
		assertFileExists(t, filepath.Join(dir, ".agenthive-claude-json-migrated"), "marker should exist")
	})

	t.Run("task mode skips migration", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "backups", ".claude.json.backup.300"), strings.Repeat("b", 3072))

		runClaudeJSONMigration(t, dir, "x", script)

		assertFileNotExists(t, filepath.Join(dir, ".claude.json"), "task mode should not copy config")
		assertFileNotExists(t, filepath.Join(dir, ".agenthive-claude-json-migrated"), "task mode should not create marker")
	})
}

func extractClaudeJSONMigrationScript() (string, error) {
	// The startup steps live in the built-in definition's setup since #639.
	setup, err := seedSetup(AgentClaude)
	if err != nil {
		return "", err
	}
	data := []byte(setup)

	return extractMarkedScript(string(data), "AGENTHIVE_CLAUDE_JSON_MIGRATION_START", "AGENTHIVE_CLAUDE_JSON_MIGRATION_END"), nil
}

func extractMarkedScript(data, startMarker, endMarker string) string {
	lines := strings.Split(data, "\n")
	var buf strings.Builder
	capturing := false
	for _, line := range lines {
		if strings.Contains(line, startMarker) {
			capturing = true
			continue
		}
		if strings.Contains(line, endMarker) {
			break
		}
		if capturing {
			buf.WriteString(line)
			buf.WriteString("\n")
		}
	}
	return buf.String()
}

func runClaudeJSONMigration(t *testing.T, configDir, taskInstructions, script string) {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(),
		"CLAUDE_CONFIG_DIR="+configDir,
		"AGENT_TASK_INSTRUCTIONS="+taskInstructions,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("migration failed: %v\n%s", err, out)
	}
}

func extractMigrationScript() (string, error) {
	// Read the entrypoint from the chart files directory.
	// The startup steps live in the built-in definition's setup since #639.
	setup, err := seedSetup(AgentClaude)
	if err != nil {
		return "", err
	}
	data := []byte(setup)

	lines := strings.Split(string(data), "\n")
	var buf strings.Builder
	capturing := false
	for _, line := range lines {
		if strings.Contains(line, "AGENTHIVE_SESSION_MIGRATION_START") {
			capturing = true
			continue
		}
		if strings.Contains(line, "AGENTHIVE_SESSION_MIGRATION_END") {
			break
		}
		if capturing {
			buf.WriteString(line)
			buf.WriteString("\n")
		}
	}
	return buf.String(), nil
}

func setupTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "projects"), 0755)
	return dir
}

func runMigration(t *testing.T, configDir, workdir, script string) {
	t.Helper()
	// Wrap the extracted function in a script that calls it.
	wrapper := script + "\n_migrate_claude_sessions\n"
	cmd := exec.Command("sh", "-c", wrapper)
	cmd.Env = append(os.Environ(),
		"CLAUDE_CONFIG_DIR="+configDir,
		"AGENT_WORKDIR="+workdir,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("migration failed: %v\n%s", err, out)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertFileExists(t *testing.T, path, msg string) {
	t.Helper()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Fatalf("%s: file does not exist: %s", msg, path)
	}
}

func assertFileNotExists(t *testing.T, path, msg string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("%s: file should not exist: %s", msg, path)
	}
}
