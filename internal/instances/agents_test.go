package instances

import "testing"

func TestResolveAgentTypeAcceptsDefinitionIDs(t *testing.T) {
	got, err := resolveAgentType("my-custom-agent")
	if err != nil {
		t.Fatal(err)
	}
	if got != AgentType("my-custom-agent") {
		t.Fatalf("got %q", got)
	}
	for _, invalid := range []string{"Upper", "with space", "-leading", "trailing-", "a/agent"} {
		if _, err := resolveAgentType(invalid); err == nil {
			t.Errorf("resolveAgentType(%q) succeeded", invalid)
		}
	}
}
