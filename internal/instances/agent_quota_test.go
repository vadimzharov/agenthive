package instances

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/vadimzharov/agenthive/internal/actor"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestAgentQuotaSettingsValidationAndPersistence(t *testing.T) {
	ctx := context.Background()
	store := NewAgentSettingsStore(fake.NewSimpleClientset(), "agenthive")
	limit := 0
	settings := AgentQuotaSettings{DefaultLimit: &limit, Overrides: map[string]*int{"local:alice": nil}}
	if err := ValidateAgentQuotaSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := store.SetAgentQuotaSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetAgentQuotaSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.DefaultLimit == nil || *got.DefaultLimit != 0 {
		t.Fatalf("defaultLimit = %v, want 0", got.DefaultLimit)
	}
	if value, ok := got.Overrides["local:alice"]; !ok || value != nil {
		t.Fatalf("null override = (%v, %t), want explicit unlimited", value, ok)
	}
	if effective, err := store.EffectiveAgentQuota(ctx, "local:alice"); err != nil || effective != nil {
		t.Fatalf("effective alice limit = %v, %v; want unlimited", effective, err)
	}
	if effective, err := store.EffectiveAgentQuota(ctx, "local:bob"); err != nil || effective == nil || *effective != 0 {
		t.Fatalf("effective bob limit = %v, %v; want 0", effective, err)
	}
}

func TestAgentQuotaSettingsRejectInvalidLimitsAndSubjects(t *testing.T) {
	for name, settings := range map[string]AgentQuotaSettings{
		"negative":               {DefaultLimit: ptrInt(-1)},
		"over maximum":           {DefaultLimit: ptrInt(10001)},
		"empty subject":          {Overrides: map[string]*int{" ": ptrInt(1)}},
		"surrounding whitespace": {Overrides: map[string]*int{" local:alice ": ptrInt(1)}},
		"override over maximum":  {Overrides: map[string]*int{"local:alice": ptrInt(10001)}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateAgentQuotaSettings(settings); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestAgentQuotaSettingsRejectDuplicateNormalizedSubjects(t *testing.T) {
	var settings AgentQuotaSettings
	if err := json.Unmarshal([]byte(`{"overrides":{"local:alice":1,"local:alice":2}}`), &settings); err == nil {
		t.Fatal("duplicate override subject accepted")
	}
	if err := json.Unmarshal([]byte(`{"defaultLimit":1,"unexpected":true}`), &settings); err == nil {
		t.Fatal("unknown quota settings field accepted")
	}
}

func TestAgentQuotaCountRules(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec StoredSpec
		want bool
	}{
		{name: "finished succeeded task", spec: StoredSpec{Mode: "task", TaskStatus: "Succeeded"}},
		{name: "finished failed task", spec: StoredSpec{Mode: "task", TaskStatus: "Failed"}},
		{name: "deleting persistent agent", spec: StoredSpec{Mode: "persistent", Deleting: true}},
		{name: "failed persistent agent", spec: StoredSpec{Mode: "persistent", TaskStatus: "Failed"}, want: true},
		{name: "running task", spec: StoredSpec{Mode: "task", TaskStatus: "Running"}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := countsAgainstAgentQuota(tc.spec); got != tc.want {
				t.Fatalf("countsAgainstAgentQuota(%+v) = %t, want %t", tc.spec, got, tc.want)
			}
		})
	}
}

func TestOwnerAgentUsageReadsCRsWithOneListAndNoGets(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	dyn := p.store.dyn.(*dynamicfake.FakeDynamicClient)
	dyn.ClearActions()
	if _, err := p.OwnerAgentUsageByOwner(context.Background()); err != nil {
		t.Fatal(err)
	}
	actions := dyn.Actions()
	if len(actions) != 1 || !actions[0].Matches("list", "agentinstances") {
		t.Fatalf("quota count actions = %#v, want one AgentInstance list and no per-agent gets", actions)
	}
}

func TestParallelCreateSerializesAtOwnerQuota(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	limit := 2
	if err := p.agentSettings.SetAgentQuotaSettings(context.Background(), AgentQuotaSettings{DefaultLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	existing := StoredSpec{Name: "existing", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "persistent", Owner: "local:alice"}
	if err := p.store.Reserve(context.Background(), existing, "existing-request"); err != nil {
		t.Fatal(err)
	}
	ctx := actor.WithRole(WithActor(context.Background(), "local:alice"), "user")
	start := make(chan struct{})
	type result struct{ err error }
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for _, name := range []string{"quota-a", "quota-b"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			<-start
			_, err := p.Create(ctx, CreateRequest{Name: name, AgentType: "claude"}, false)
			results <- result{err: err}
		}(name)
	}
	close(start)
	wg.Wait()
	close(results)
	succeeded, quotaBlocked := 0, 0
	for result := range results {
		if result.err == nil {
			succeeded++
		} else if errors.Is(result.err, ErrOwnerQuotaLimit) {
			if result.err.Error() != "agent quota reached: 2 of 2 agents in use" {
				t.Fatalf("quota error = %q", result.err)
			}
			quotaBlocked++
		} else {
			t.Fatalf("Create failed unexpectedly: %v", result.err)
		}
	}
	if succeeded != 1 || quotaBlocked != 1 {
		t.Fatalf("successful creates = %d, quota rejections = %d; want one each", succeeded, quotaBlocked)
	}
}

func TestAdminCreateIsUnlimited(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	zero := 0
	if err := p.agentSettings.SetAgentQuotaSettings(context.Background(), AgentQuotaSettings{DefaultLimit: &zero}); err != nil {
		t.Fatal(err)
	}
	ctx := actor.WithRole(WithActor(context.Background(), "local:admin"), "admin")
	parent, err := p.Create(ctx, CreateRequest{Name: "admin-over-limit", AgentType: "claude"}, false)
	if err != nil {
		t.Fatalf("admin Create at zero quota: %v", err)
	}
	if _, err := p.Create(ctx, CreateRequest{Name: "admin-child-over-limit", AgentType: "claude", ParentID: parent.Spec.ID}, false); err != nil {
		t.Fatalf("admin-owned child Create at zero quota: %v", err)
	}
}

func TestTemplatePreflightDoesNotConsumeOwnerQuota(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	zero := 0
	if err := p.agentSettings.SetAgentQuotaSettings(context.Background(), AgentQuotaSettings{DefaultLimit: &zero}); err != nil {
		t.Fatal(err)
	}
	ctx := actor.WithRole(WithActor(context.Background(), "local:alice"), "user")
	req := CreateRequest{Name: "template-check", AgentType: "claude"}
	if _, err := p.CheckCreateAvailable(ctx, req); !errors.Is(err, ErrOwnerQuotaLimit) {
		t.Fatalf("ordinary preflight error = %v, want owner quota limit", err)
	}
	if _, err := p.CheckCreateAvailableForTemplate(ctx, req); err != nil {
		t.Fatalf("template preflight at quota limit failed: %v", err)
	}
}

func TestUserChildCreateUsesOwnerQuota(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	limit := 1
	if err := p.agentSettings.SetAgentQuotaSettings(context.Background(), AgentQuotaSettings{DefaultLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	parent := StoredSpec{Name: "alice-parent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "persistent", Owner: "local:alice"}
	if err := p.store.Reserve(context.Background(), parent, "parent-request"); err != nil {
		t.Fatal(err)
	}
	ctx := actor.WithRole(WithActor(context.Background(), "local:alice"), "user")
	_, err := p.Create(ctx, CreateRequest{Name: "alice-child", AgentType: "claude", ParentID: parent.ID}, false)
	if !errors.Is(err, ErrOwnerQuotaLimit) || err.Error() != "agent quota reached: 1 of 1 agents in use" {
		t.Fatalf("user child create error = %v, want owner's quota conflict", err)
	}
}

func TestOwnershipTransferSucceedsAtTargetOwnerQuota(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	zero := 0
	if err := p.agentSettings.SetAgentQuotaSettings(context.Background(), AgentQuotaSettings{DefaultLimit: &zero}); err != nil {
		t.Fatal(err)
	}
	spec := StoredSpec{Name: "transfer-at-limit", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "persistent", Owner: "local:alice"}
	if err := p.store.Reserve(context.Background(), spec, "transfer-request"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.TransferOwner(context.Background(), spec.ID, "local:bob"); err != nil {
		t.Fatalf("transfer to owner at quota limit failed: %v", err)
	}
	used, err := p.OwnerAgentUsage(context.Background(), "local:bob")
	if err != nil || used != 1 {
		t.Fatalf("target owner's usage = %d, %v; want transfer counted at 1", used, err)
	}
}

func TestOwnerQuotaWinsWhenChildAndOwnerLimitsAreFull(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	limit := 2
	if err := p.agentSettings.SetAgentQuotaSettings(context.Background(), AgentQuotaSettings{DefaultLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	parent := StoredSpec{Name: "quota-parent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "persistent", Owner: "local:alice", Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"maxChildren":1}`)}}
	child := StoredSpec{Name: "quota-child", ID: "bcdfghjklmnpq", Namespace: "hive-bcdfghjklmnpq", AgentType: AgentClaude, Mode: "persistent", Owner: "local:alice", ParentID: parent.ID}
	if err := p.store.Reserve(context.Background(), parent, "parent-request"); err != nil {
		t.Fatal(err)
	}
	if err := p.store.Reserve(context.Background(), child, "child-request"); err != nil {
		t.Fatal(err)
	}
	ctx := actor.WithRole(WithActor(context.Background(), "local:alice"), "user")
	_, err := p.Create(ctx, CreateRequest{Name: "third-child", AgentType: "claude", ParentID: parent.ID}, false)
	if !errors.Is(err, ErrOwnerQuotaLimit) {
		t.Fatalf("Create error = %v, want owner quota to take precedence over full child limit", err)
	}
}

func TestLoweringOwnerQuotaDoesNotTouchAgentsAndBlocksNextCreate(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	limit := 2
	if err := p.agentSettings.SetAgentQuotaSettings(context.Background(), AgentQuotaSettings{DefaultLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	existing := StoredSpec{Name: "existing-over-limit", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "persistent", Owner: "local:alice"}
	if err := p.store.Reserve(context.Background(), existing, "existing-request"); err != nil {
		t.Fatal(err)
	}
	limit = 0
	if err := p.agentSettings.SetAgentQuotaSettings(context.Background(), AgentQuotaSettings{DefaultLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	before, err := p.store.GetCR(context.Background(), existing.ID)
	if err != nil {
		t.Fatal(err)
	}
	ctx := actor.WithRole(WithActor(context.Background(), "local:alice"), "user")
	_, err = p.Create(ctx, CreateRequest{Name: "blocked-after-lowering", AgentType: "claude"}, false)
	if !errors.Is(err, ErrOwnerQuotaLimit) {
		t.Fatalf("Create error = %v, want quota limit", err)
	}
	after, err := p.store.GetCR(context.Background(), existing.ID)
	if err != nil {
		t.Fatal(err)
	}
	if before.ResourceVersion != after.ResourceVersion {
		t.Fatalf("lowering quota touched existing agent: resourceVersion %q -> %q", before.ResourceVersion, after.ResourceVersion)
	}
}

func ptrInt(value int) *int { return &value }
