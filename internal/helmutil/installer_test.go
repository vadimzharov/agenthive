package helmutil

import (
	"testing"
	"time"
)

func TestHookTimeoutAllowsVolumeProvisioning(t *testing.T) {
	if hookTimeout != 15*time.Minute {
		t.Fatalf("hook timeout = %s, want 15m for volume binding and scheduling", hookTimeout)
	}
}
