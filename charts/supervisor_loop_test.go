package charts

import (
	"os/exec"
	"testing"
)

func TestSupervisorLoop(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not installed")
	}
	cmd := exec.Command("sh", "../hack/test-supervisor-loop.sh")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("supervisor loop test failed: %v\n%s", err, out)
	}
}
