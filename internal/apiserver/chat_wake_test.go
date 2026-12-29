package apiserver

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWakeCommandScriptReadsUntrustedTextFromPrivateFile(t *testing.T) {
	dir := t.TempDir()
	messageFile := filepath.Join(dir, "message")
	outFile := filepath.Join(dir, "received")
	text := "quotes ' \"; $(touch " + filepath.Join(dir, "injected") + ") `echo no`\n" + strings.Repeat("x", 16*1024)
	if err := os.WriteFile(messageFile, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	script := wakeCommandScript([]string{"/bin/sh", "-c", `cat "$AGENTHIVE_WAKE_MESSAGE_FILE" > "$AGENTHIVE_WAKE_OUT"`}, true)
	if strings.Contains(script, text) {
		t.Fatal("user text was embedded in the command script")
	}
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Env = append(os.Environ(), "AGENTHIVE_WAKE_MESSAGE_FILE="+messageFile, "AGENTHIVE_WAKE_OUT="+outFile)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("wake script failed: %v (output bytes %d)", err, len(output))
	}
	got, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != text {
		t.Fatal("wake script changed the answer text")
	}
	if _, err := os.Stat(messageFile); !os.IsNotExist(err) {
		t.Fatal("wake script did not remove its private input file")
	}
	if _, err := os.Stat(filepath.Join(dir, "injected")); !os.IsNotExist(err) {
		t.Fatal("answer text was executed as shell syntax")
	}
}
