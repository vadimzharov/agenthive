package k8sutil

import (
	"os"
	"testing"

	"k8s.io/client-go/rest"
)

func TestTunedDetectsDeadConnectionsAndKeepsStreams(t *testing.T) {
	t.Setenv("HTTP2_READ_IDLE_TIMEOUT_SECONDS", "")
	t.Setenv("HTTP2_PING_TIMEOUT_SECONDS", "7")
	cfg := tuned(&rest.Config{})
	if got := os.Getenv("HTTP2_READ_IDLE_TIMEOUT_SECONDS"); got != "10" {
		t.Errorf("read idle timeout = %q, want 10", got)
	}
	if got := os.Getenv("HTTP2_PING_TIMEOUT_SECONDS"); got != "7" {
		t.Errorf("ping timeout = %q, want the admin's 7", got)
	}
	if cfg.Timeout != 0 {
		t.Errorf("Timeout = %s: it would cut watches and followed logs", cfg.Timeout)
	}
}
