package instances

import (
	"context"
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
	if err := p.validateAgentDefinition(context.Background(), AgentOpenCode); err != nil {
		t.Fatalf("valid seed rejected: %v", err)
	}
	d.Status.Conditions[0].Status = metav1.ConditionFalse
	d.Status.Conditions[0].Reason = "InvalidTemplate"
	d.Status.Conditions[0].Message = "bad template"
	if err := c.Status().Update(context.Background(), &d); err != nil {
		t.Fatal(err)
	}
	if err := p.validateAgentDefinition(context.Background(), AgentOpenCode); err == nil || !strings.Contains(err.Error(), "opencode") || !strings.Contains(err.Error(), "bad template") {
		t.Fatalf("invalid seed error = %v", err)
	}
}
