package instances

import (
	"context"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

func TestCreateRejectsNodeSchedulingWhenSettingDisabled(t *testing.T) {
	settings := NewAgentSettingsStore(fake.NewSimpleClientset(), storeTestNS)
	p := &Provisioner{agentSettings: settings}
	req := CreateRequest{NodeSelector: map[string]string{"pool": "agents"}}
	if _, err := p.Create(context.Background(), req, false); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("Create error=%v, want disabled node scheduling rejection", err)
	}
	if _, err := p.CheckCreateAvailable(context.Background(), req); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("CheckCreateAvailable error=%v, want disabled node scheduling rejection", err)
	}
}
