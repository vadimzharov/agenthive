package instances

import (
	"context"
	"strings"
	"testing"
)

// Regression for the round-C live bug: the rendered-name check used to
// render the user's own custom variables and then reject each of them as
// "managed by AgentHive". An ordinary name must pass the create precheck;
// a name the rendered chart sets must still be rejected.
func TestCheckCreateAvailableCustomEnvRenderedNames(t *testing.T) {
	ctx := context.Background()
	p := newTestProvisionerWithVersion(t, "v1.31.0")

	for _, agentType := range []string{"opencode", "claude", "codex"} {
		req := CreateRequest{
			AgentType: agentType,
			Name:      "env-check-" + agentType,
			Mode:      "persistent",
			Env:       []EnvVar{{Name: "FOO", Value: "bar"}, {Name: "GIT_AUTHOR_NAME", Value: "test-agent"}},
		}
		if _, err := p.CheckCreateAvailable(ctx, req); err != nil {
			t.Fatalf("%s: ordinary custom variables rejected: %v", agentType, err)
		}
	}

	req := CreateRequest{
		AgentType: "opencode",
		Name:      "env-check-reserved",
		Mode:      "persistent",
		Env:       []EnvVar{{Name: "HOME", Value: "/tmp"}},
	}
	if _, err := p.CheckCreateAvailable(ctx, req); err == nil || !strings.Contains(err.Error(), "HOME") {
		t.Fatalf("got %v, want HOME rejected", err)
	}
}
