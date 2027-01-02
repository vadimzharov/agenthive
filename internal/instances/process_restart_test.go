package instances

import (
	"context"
	"errors"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

func TestRestartProcessValidation(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), "agenthive")
	ctx := context.Background()
	p := &Provisioner{k8s: client, store: store}

	tests := []struct {
		name      string
		spec      StoredSpec
		reason    string
		proxyMode string
	}{
		{
			name:   "task-mode",
			spec:   StoredSpec{Name: "ah-tm", ID: "testid01", Namespace: "ah-tm", WorkloadName: "opencode-01", AgentType: AgentOpenCode, Mode: "task"},
			reason: "task-mode",
		},
		{
			name:   "provisioning",
			spec:   StoredSpec{Name: "ah-pr", ID: "testid02", Namespace: "ah-pr", WorkloadName: "opencode-01", AgentType: AgentOpenCode, Mode: "persistent", Provisioning: true},
			reason: "not-provisioned",
		},
		{
			name:   "stopped",
			spec:   StoredSpec{Name: "ah-st", ID: "testid03", Namespace: "ah-st", WorkloadName: "opencode-01", AgentType: AgentOpenCode, Mode: "persistent", Stopped: true},
			reason: "not-running",
		},
		{
			name:   "terminal-agent",
			spec:   StoredSpec{Name: "ah-ta", ID: "testid04", Namespace: "ah-ta", WorkloadName: "claude-01", AgentType: AgentClaude, Mode: "persistent"},
			reason: "not-web-agent",
		},
		{
			name:      "proxy-switch-pending",
			spec:      StoredSpec{Name: "ah-pp", ID: "testid05", Namespace: "ah-pp", WorkloadName: "opencode-01", AgentType: AgentOpenCode, Mode: "persistent", EgressProxy: boolPtr(false)},
			reason:    "restart-pending",
			proxyMode: "required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mode := tt.proxyMode
			if mode == "" {
				mode = "off"
			}
			p.networkPolicySetting.Store(&NetworkPolicySetting{EgressProxyMode: mode})
			if err := store.Reserve(ctx, tt.spec, "r1"); err != nil {
				t.Fatal(err)
			}
			_, err := p.RestartProcess(ctx, tt.spec.ID)
			var prun *ProcessRestartUnavailable
			if !errors.As(err, &prun) {
				t.Fatalf("expected ProcessRestartUnavailable, got: %v", err)
			}
			if prun.Reason != tt.reason {
				t.Fatalf("reason = %q, want %q", prun.Reason, tt.reason)
			}
		})
	}
}

func TestProcessRestartUnavailableError(t *testing.T) {
	tests := []struct {
		reason   string
		contains string
	}{
		{"old-entrypoint", "outdated entrypoint"},
		{"restart-pending", "full pod restart"},
		{"not-running", "not running"},
		{"task-mode", "task-mode"},
		{"not-web-agent", "web agents"},
		{"not-provisioned", "still being created"},
		{"unknown", "not available"},
	}
	for _, tt := range tests {
		e := &ProcessRestartUnavailable{Reason: tt.reason}
		if e.Reason != tt.reason {
			t.Errorf("Reason = %q, want %q", e.Reason, tt.reason)
		}
	}
}
