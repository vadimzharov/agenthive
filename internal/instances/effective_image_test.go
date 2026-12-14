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
		agent                      AgentType
		repo, tag                  string
		wantRepo, want, wantDigest string
	}{
		{AgentOpenCode, "", "", "ghcr.io/anomalyco/opencode", "1.19.6", ""},
		{AgentOpenCode, "ghcr.io/anomalyco/opencode", "latest", "ghcr.io/anomalyco/opencode", "1.19.6", ""},
		{AgentClaude, "node", "22-alpine", "node", "22-alpine", ""},
		{AgentOpenCode, "registry.example/opencode", "custom", "registry.example/opencode", "custom", ""},
		{AgentCodex, "registry.example/node", "22", "registry.example/node", "22", ""},
	} {
		repo, tag, digest, err := p.effectiveAgentImage(context.Background(), StoredSpec{AgentType: tc.agent, ImageRepository: tc.repo, ImageTag: tc.tag}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if repo != tc.wantRepo || tag != tc.want || digest != tc.wantDigest {
			t.Errorf("%s %s:%s -> %s:%s, want %s:%s", tc.agent, tc.repo, tc.tag, repo, tag, tc.wantRepo, tc.want)
		}
	}

	repo, tag, digest, err := p.effectiveAgentImage(context.Background(), StoredSpec{AgentType: AgentClaude, ImageRepository: "node", ImageTag: "22-alpine"}, map[string]AgentDefinitionSettings{
		string(AgentClaude): {Image: &AgentDefinitionImage{Reference: "registry.example:5000/team/claude@sha256:abcdef"}},
	})
	if err != nil || repo != "registry.example:5000/team/claude" || tag != "" || digest != "sha256:abcdef" {
		t.Fatalf("digest override = %s:%s@%s, err=%v", repo, tag, digest, err)
	}
}
