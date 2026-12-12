package instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type requiredEnvMetadata struct {
	CredentialReader
	items []CredentialMetadata
}

func (r requiredEnvMetadata) CredentialMetadataList(context.Context) ([]CredentialMetadata, error) {
	return r.items, nil
}

func TestValidateRequiredEnvCredentials(t *testing.T) {
	info := []CapabilityInfo{{ID: "telegram", Requires: &CapabilityRequires{EnvCredentialKeys: []string{"TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID"}}}}
	base := StoredSpec{Capabilities: map[string]json.RawMessage{"telegram": json.RawMessage(`{}`)}}
	t.Run("no credential names missing keys and never values", func(t *testing.T) {
		p := &Provisioner{creds: requiredEnvMetadata{}}
		err := p.validateRequiredEnvCredentials(context.Background(), &base, info)
		if err == nil || !strings.Contains(err.Error(), "TELEGRAM_BOT_TOKEN") || !strings.Contains(err.Error(), "TELEGRAM_CHAT_ID") || strings.Contains(err.Error(), "SECRET_VALUE") {
			t.Fatalf("error = %v, want missing key names and no value", err)
		}
	})
	t.Run("one key missing", func(t *testing.T) {
		p := &Provisioner{creds: requiredEnvMetadata{items: []CredentialMetadata{{ID: "first", Kind: "env", EnvKeys: []string{"TELEGRAM_BOT_TOKEN"}}}}}
		spec := base
		spec.EnvCredentialIDs = []string{"first"}
		err := p.validateRequiredEnvCredentials(context.Background(), &spec, info)
		if err == nil || !strings.Contains(err.Error(), "TELEGRAM_CHAT_ID") || strings.Contains(err.Error(), "TELEGRAM_BOT_TOKEN") {
			t.Fatalf("error = %v, want only missing chat ID", err)
		}
	})
	t.Run("keys split across credentials", func(t *testing.T) {
		p := &Provisioner{creds: requiredEnvMetadata{items: []CredentialMetadata{
			{ID: "first", Kind: "env", EnvKeys: []string{"TELEGRAM_BOT_TOKEN"}},
			{ID: "second", Kind: "env", EnvKeys: []string{"TELEGRAM_CHAT_ID"}},
		}}}
		spec := base
		spec.EnvCredentialIDs = []string{"first", "second"}
		if err := p.validateRequiredEnvCredentials(context.Background(), &spec, info); err != nil {
			t.Fatalf("split credentials rejected: %v", err)
		}
	})
	t.Run("custom env does not count", func(t *testing.T) {
		p := &Provisioner{creds: requiredEnvMetadata{}}
		spec := base
		spec.Env = []EnvVar{{Name: "TELEGRAM_BOT_TOKEN", Value: "SECRET_VALUE"}, {Name: "TELEGRAM_CHAT_ID", Value: "123"}}
		err := p.validateRequiredEnvCredentials(context.Background(), &spec, info)
		if err == nil || strings.Contains(err.Error(), "SECRET_VALUE") {
			t.Fatalf("error = %v, custom env counted or leaked value", err)
		}
	})
}

func TestCreateCheckAndUpdateRequireEnvCredentialKeys(t *testing.T) {
	ctx := context.Background()
	p := &Provisioner{creds: requiredEnvMetadata{items: []CredentialMetadata{
		{ID: "token", Kind: "env", EnvKeys: []string{"TELEGRAM_BOT_TOKEN"}},
		{ID: "chat", Kind: "env", EnvKeys: []string{"TELEGRAM_CHAT_ID"}},
	}}, extensionRenderer: NewExtensionRenderer(newRendererClient(t, realSeededCapabilityObjects(t, "agenthive")...), "agenthive")}
	capabilities := map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "telegram": json.RawMessage(`{}`)}
	preflight := newTestProvisionerWithVersion(t, "v1.31.0")
	preflight.extensionRenderer = p.extensionRenderer
	if _, err := preflight.CheckCreateAvailable(ctx, CreateRequest{Name: "telegram-check", AgentType: "opencode", Mode: "persistent", Capabilities: capabilities}); err == nil || !strings.Contains(err.Error(), "TELEGRAM_BOT_TOKEN") {
		t.Fatalf("create preflight without env credentials error = %v", err)
	}
	create := CreateRequest{AgentType: "opencode", Mode: "persistent", Capabilities: capabilities}
	if err := p.validateCreateCapabilities(ctx, create); err == nil || !strings.Contains(err.Error(), "TELEGRAM_BOT_TOKEN") || !strings.Contains(err.Error(), "TELEGRAM_CHAT_ID") {
		t.Fatalf("create without env credentials error = %v", err)
	}
	create.EnvCredentialIDs = []string{"token"}
	if err := p.validateCreateCapabilities(ctx, create); err == nil || !strings.Contains(err.Error(), "TELEGRAM_CHAT_ID") || strings.Contains(err.Error(), "TELEGRAM_BOT_TOKEN") {
		t.Fatalf("create with one key error = %v", err)
	}
	create.EnvCredentialIDs = []string{"token", "chat"}
	if err := p.validateCreateCapabilities(ctx, create); err != nil {
		t.Fatalf("create with keys split across credentials rejected: %v", err)
	}

	existing := &StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Capabilities: capabilities, EnvCredentialIDs: []string{"token", "chat"}}
	if err := p.validateUpdateCapabilities(ctx, existing, UpdateRequest{EnvCredentialIDs: []string{"token"}}); err == nil || !strings.Contains(err.Error(), "TELEGRAM_CHAT_ID") {
		t.Fatalf("update attaching only one credential error = %v", err)
	}
	if err := p.validateUpdateCapabilities(ctx, existing, UpdateRequest{EnvCredentialIDs: []string{"token", "chat"}}); err != nil {
		t.Fatalf("update with both credentials rejected: %v", err)
	}
	if err := p.validateUpdateCapabilities(ctx, existing, UpdateRequest{EnvCredentialIDs: []string{}}); err == nil || !strings.Contains(err.Error(), "TELEGRAM_BOT_TOKEN") {
		t.Fatalf("update detaching credentials error = %v", err)
	}
	broken := *existing
	broken.EnvCredentialIDs = []string{"token"}
	if err := p.validateUpdateCapabilities(ctx, &broken, UpdateRequest{}); err != nil {
		t.Fatalf("unrelated update rejected after the credential lost a key: %v", err)
	}
	if err := p.validateUpdateCapabilities(ctx, &broken, UpdateRequest{EnvCredentialIDs: []string{"token"}, Capabilities: capabilities}); err != nil {
		t.Fatalf("update that resends the same credentials and capabilities rejected: %v", err)
	}
	staleNames := *existing
	staleNames.EnvCredentialIDs = nil
	staleNames.EnvCredentialNames = []string{"saved-token", "saved-chat"}
	p.creds = requiredEnvMetadata{items: []CredentialMetadata{
		{ID: "token", Name: "saved-token", Kind: "env", EnvKeys: []string{"TELEGRAM_BOT_TOKEN"}},
		{ID: "chat", Name: "saved-chat", Kind: "env", EnvKeys: []string{"TELEGRAM_CHAT_ID"}},
	}}
	if err := p.validateUpdateCapabilities(ctx, &staleNames, UpdateRequest{EnvCredentialIDs: []string{}}); err == nil || !strings.Contains(err.Error(), "TELEGRAM_BOT_TOKEN") {
		t.Fatalf("update with cleared IDs retained old names: %v", err)
	}
}
