package instances

import (
	"context"
	"encoding/json"
	"testing"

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
}

func ptrInt(value int) *int { return &value }
