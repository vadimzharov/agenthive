package instances

import "testing"

func TestComputeAgentImageChange(t *testing.T) {
	for _, tc := range []struct{ name, from, to, want string }{
		{"v1 to v2", "ghcr.io/anomalyco/opencode:1.19.6", "ghcr.io/anomalyco/opencode:2.6.7", "opencode-v1-to-v2"},
		{"v2 to v2", "ghcr.io/anomalyco/opencode:2.6.6", "ghcr.io/anomalyco/opencode:2.6.7", ""},
		{"v1 to v1", "ghcr.io/anomalyco/opencode:1.19.5", "ghcr.io/anomalyco/opencode:1.19.6", ""},
		{"latest", "ghcr.io/anomalyco/opencode:latest", "ghcr.io/anomalyco/opencode:2.6.7", "opencode-version-unknown"},
		{"digest", "ghcr.io/anomalyco/opencode@sha256:abc", "ghcr.io/anomalyco/opencode:2.6.7", "opencode-version-unknown"},
		{"custom", "example/opencode:custom", "ghcr.io/anomalyco/opencode:2.6.7", "opencode-version-unknown"},
		{"stopped agent", "ghcr.io/anomalyco/opencode:1.19.6", "ghcr.io/anomalyco/opencode:2.6.7", "opencode-v1-to-v2"},
		{"pinned image unchanged", "example/opencode:custom", "example/opencode:custom", ""},
		{"edited definition", "ghcr.io/anomalyco/opencode:1.19.6", "example/opencode:2.6.7", "opencode-v1-to-v2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeAgentImageChange(AgentOpenCode, "persistent", tc.from, tc.to)
			if tc.want == "" {
				if got != nil && got.Warning != nil {
					t.Fatalf("change = %#v, want no warning", got)
				}
				return
			}
			if got == nil || got.Warning == nil || got.Warning.Code != tc.want {
				t.Fatalf("change = %#v, want warning %q", got, tc.want)
			}
		})
	}
	if got := ComputeAgentImageChange(AgentClaude, "persistent", "a:1.0.0", "a:2.0.0"); got != nil {
		t.Fatalf("Claude change = %#v", got)
	}
	if got := ComputeAgentImageChange(AgentOpenCode, "task", "a:1.0.0", "a:2.0.0"); got != nil {
		t.Fatalf("task change = %#v", got)
	}
}
