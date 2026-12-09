package instances

import (
	"context"
	"testing"
)

// TestEffectiveAgentImageFollowsDefinition: no override, or a pre-#640
// built-in default stored as if it were one, follows the definition; a real
// override is kept.
func TestEffectiveAgentImageFollowsDefinition(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	for _, tc := range []struct {
		agent          AgentType
		repo, tag      string
		wantRepo, want string
	}{
		{AgentOpenCode, "", "", "ghcr.io/anomalyco/opencode", "1.19.6"},
		{AgentOpenCode, "ghcr.io/anomalyco/opencode", "latest", "ghcr.io/anomalyco/opencode", "1.19.6"},
		{AgentClaude, "node", "22-alpine", "node", "22-alpine"},
		{AgentOpenCode, "registry.example/opencode", "custom", "registry.example/opencode", "custom"},
		{AgentCodex, "registry.example/node", "22", "registry.example/node", "22"},
	} {
		repo, tag, err := p.effectiveAgentImage(context.Background(), StoredSpec{AgentType: tc.agent, ImageRepository: tc.repo, ImageTag: tc.tag})
		if err != nil {
			t.Fatal(err)
		}
		if repo != tc.wantRepo || tag != tc.want {
			t.Errorf("%s %s:%s -> %s:%s, want %s:%s", tc.agent, tc.repo, tc.tag, repo, tag, tc.wantRepo, tc.want)
		}
	}
}
