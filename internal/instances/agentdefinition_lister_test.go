package instances

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestProvisionerDefinitionValidationUsesSeededDefinitions(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(context.Background(), c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var d v1alpha1.AgentDefinition
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "agenthive", Name: "opencode"}, &d); err != nil {
		t.Fatal(err)
	}
	d.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	if err := c.Status().Update(context.Background(), &d); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{}
	p.SetDefinitionClient(c, "agenthive")
	// A missing definition falls back to the last known legacy profile.
	if got := p.agentProfile(context.Background(), AgentClaude); !reflect.DeepEqual(got, agentProfiles[AgentClaude]) {
		t.Fatalf("missing definition profile = %#v, want legacy profile %#v", got, agentProfiles[AgentClaude])
	}
	if err := p.validateAgentDefinition(context.Background(), AgentOpenCode); err != nil {
		t.Fatalf("valid seed rejected: %v", err)
	}
	custom := d.DeepCopy()
	custom.Name = "custom-agent"
	custom.ResourceVersion = ""
	custom.UID = ""
	custom.Status.Conditions[0].Status = metav1.ConditionTrue
	if err := c.Create(context.Background(), custom); err != nil {
		t.Fatal(err)
	}
	if err := p.validateAgentDefinition(context.Background(), AgentType("custom-agent")); err == nil || err.Error() != `agent definition "custom-agent" can't be used yet: custom agent types need the generic agent pod (#639)` {
		t.Fatalf("custom definition guard error = %v", err)
	}
	if got := p.agentProfile(context.Background(), AgentOpenCode); got.DisplayName != "opencode" || !got.SupportsOpencodeConfig {
		t.Fatalf("valid definition profile = %#v", got)
	}
	d.Status.Conditions[0].Status = metav1.ConditionFalse
	d.Status.Conditions[0].Reason = "InvalidTemplate"
	d.Status.Conditions[0].Message = "bad template"
	if err := c.Status().Update(context.Background(), &d); err != nil {
		t.Fatal(err)
	}
	if got := p.agentProfile(context.Background(), AgentOpenCode); !reflect.DeepEqual(got, agentProfiles[AgentOpenCode]) {
		t.Fatalf("invalid definition profile = %#v, want legacy profile %#v", got, agentProfiles[AgentOpenCode])
	}
	if err := p.validateAgentDefinition(context.Background(), AgentOpenCode); err == nil || !strings.Contains(err.Error(), "opencode") || !strings.Contains(err.Error(), "bad template") {
		t.Fatalf("invalid seed error = %v", err)
	}
}
