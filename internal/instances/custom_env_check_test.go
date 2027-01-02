package instances

import (
	"context"
	"errors"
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

func TestCheckCreateRejectsProxyManagedEnvironmentNames(t *testing.T) {
	ctx := context.Background()
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	p.networkPolicySetting.Store(&NetworkPolicySetting{EgressProxyMode: "required"})
	p.networkPolicyInitialized.Store(true)
	req := CreateRequest{
		AgentType: "opencode", Name: "proxy-env-check", Mode: "persistent",
		Env: []EnvVar{{Name: "HTTP_PROXY", Value: "must-not-appear-in-errors"}},
	}
	_, err := p.CheckCreateAvailable(ctx, req)
	var conflict ProxyEnvironmentConflictError
	if !errors.As(err, &conflict) || len(conflict.Names) != 1 || conflict.Names[0] != "HTTP_PROXY" {
		t.Fatalf("error = %#v, want proxy variable name only", err)
	}
	if strings.Contains(err.Error(), "must-not-appear-in-errors") {
		t.Fatal("proxy variable value appeared in error")
	}
}

func TestProxyManagedCredentialEnvKeysAreRejected(t *testing.T) {
	p := &Provisioner{creds: requiredEnvMetadata{items: []CredentialMetadata{{ID: "proxy-key", Kind: "env", EnvKeys: []string{"NO_PROXY", "TOKEN"}}}}}
	got := p.proxyEnvOverrideNames(context.Background(), StoredSpec{EnvCredentialIDs: []string{"proxy-key"}})
	if len(got) != 1 || got[0] != "NO_PROXY" {
		t.Fatalf("proxy-managed credential keys = %v, want [NO_PROXY]", got)
	}
}

func TestProxyEnvUpdatePreservesExistingValuesAndReportsNames(t *testing.T) {
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	existing := StoredSpec{Env: []EnvVar{{Name: "https_proxy", Value: "old-value"}}}
	if err := p.validateProxyEnvChanges(context.Background(), existing, existing, UpdateRequest{Tags: []string{"edited"}}); err != nil {
		t.Fatalf("unrelated edit rejected existing value: %v", err)
	}
	err := p.validateProxyEnvChanges(context.Background(), existing, StoredSpec{Env: []EnvVar{{Name: "HTTPS_PROXY", Value: "new-value"}}}, UpdateRequest{Env: []EnvVar{{Name: "HTTPS_PROXY", Value: "new-value"}}})
	var conflict ProxyEnvironmentConflictError
	if !errors.As(err, &conflict) || len(conflict.Names) != 1 || conflict.Names[0] != "HTTPS_PROXY" {
		t.Fatalf("changed value error = %#v, want variable name only", err)
	}
	if strings.Contains(err.Error(), "new-value") || strings.Contains(err.Error(), "old-value") {
		t.Fatalf("environment value leaked in error: %v", err)
	}
}
