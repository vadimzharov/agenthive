package instances

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentFileCopyModes(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	dest := filepath.Join(root, "dest")
	if err := os.MkdirAll(source, 0755); err != nil {
		t.Fatal(err)
	}
	for key, content := range map[string]string{"seed": "seed value", "empty-seed": "seed value", "replace": "replacement"} {
		if err := os.WriteFile(filepath.Join(source, key), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	seedPath := filepath.Join(dest, "nested", "seed.conf")
	emptySeedPath := filepath.Join(dest, "nested", "empty-seed.conf")
	replacePath := filepath.Join(dest, "nested", "replace.conf")
	manifest := filepath.Join(root, "manifest.tsv")
	contents := "seed\t" + seedPath + "\tseed\nempty-seed\t" + emptySeedPath + "\tseed\nreplace\t" + replacePath + "\treplace\n"
	if err := os.WriteFile(manifest, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join("..", "..", "charts", "agenthive-instance", "files", "agent-files.sh")
	run := func() {
		t.Helper()
		cmd := exec.Command("sh", "-c", `. "$1"; agenthive_copy_files`, "agent-files-test", helper)
		cmd.Env = append(os.Environ(), "AGENTHIVE_AGENT_FILES_MANIFEST="+manifest, "AGENTHIVE_AGENT_FILES_SOURCE="+source)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("agenthive_copy_files: %v: %s", err, output)
		}
	}
	run()
	if err := os.WriteFile(emptySeedPath, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(seedPath, []byte("user edit"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(replacePath, []byte("user edit"), 0644); err != nil {
		t.Fatal(err)
	}
	run()
	seed, _ := os.ReadFile(seedPath)
	replace, _ := os.ReadFile(replacePath)
	emptySeed, _ := os.ReadFile(emptySeedPath)
	if string(seed) != "user edit" || string(emptySeed) != "seed value" || string(replace) != "replacement" {
		t.Fatalf("seed=%q emptySeed=%q replace=%q", seed, emptySeed, replace)
	}
	if strings.Contains(string(replace), "user edit") {
		t.Fatal("replace retained the user edit")
	}
}
