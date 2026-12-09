package instances

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"
)

func dryRunDefinition(t testing.TB) (*Provisioner, *v1alpha1.AgentDefinition) {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	var d v1alpha1.AgentDefinition
	for _, seed := range agentseeds.Seeds() {
		if seed.ID == "opencode" {
			if err := yaml.Unmarshal([]byte(seed.YAML), &d); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	d.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue}}
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	p.SetDefinitionClient(c, "agenthive")
	t.Cleanup(func() { definitionLookup.Store(nil) })
	return p, &d
}

func TestValidateDefinitionRenderReportsTemplateErrorAndCleansOverlay(t *testing.T) {
	p, d := dryRunDefinition(t)
	d.Spec.Files = append(d.Spec.Files, v1alpha1.AgentFileSpec{Path: "/home/opencode/bad", Mode: "0644", Content: "{{ .missing.value }}"})
	errs := p.ValidateDefinitionRender(context.Background(), d)
	if len(errs) == 0 || !strings.Contains(errs[0].Error(), "render.persistent") {
		t.Fatalf("errors = %v", errs)
	}
	draftDefinitions.RLock()
	remaining := len(draftDefinitions.items)
	draftDefinitions.RUnlock()
	if remaining != 0 {
		t.Fatalf("draft overlay leaked %d entries", remaining)
	}
}

func TestValidateDefinitionRenderReportsMissingKeyInEnv(t *testing.T) {
	p, d := dryRunDefinition(t)
	d.Spec.Env = append(d.Spec.Env, v1alpha1.AgentEnvSpec{Name: "OPTIONAL", Value: "{{ .missing.value }}"})
	errs := p.ValidateDefinitionRender(context.Background(), d)
	if len(errs) == 0 || !strings.Contains(errs[0].Error(), "env OPTIONAL") || !strings.Contains(errs[0].Error(), "render.persistent") {
		t.Fatalf("errors = %v", errs)
	}
}

func TestValidateDefinitionRenderValidDefinition(t *testing.T) {
	p, d := dryRunDefinition(t)
	if errs := p.ValidateDefinitionRender(context.Background(), d); len(errs) != 0 {
		t.Fatalf("valid definition errors: %v", errs)
	}
}

func TestDraftDefinitionOverlayIsRequestScoped(t *testing.T) {
	one := &v1alpha1.AgentDefinition{ObjectMeta: metav1.ObjectMeta{Name: "one"}, Spec: v1alpha1.AgentDefinitionSpec{Summary: "one"}}
	two := &v1alpha1.AgentDefinition{ObjectMeta: metav1.ObjectMeta{Name: "two"}, Spec: v1alpha1.AgentDefinitionSpec{Summary: "two"}}
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, draft := range []*v1alpha1.AgentDefinition{one, two} {
		draft := draft
		go func() {
			<-start
			typ, cleanup, err := registerDraftDefinition(draft)
			if err != nil {
				done <- err
				return
			}
			defer cleanup()
			got := agentSpecFor(typ)
			if got == nil || got.Summary != draft.Spec.Summary {
				done <- fmt.Errorf("overlay for %s returned %#v", draft.Name, got)
				return
			}
			done <- nil
		}()
	}
	close(start)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	draftDefinitions.RLock()
	remaining := len(draftDefinitions.items)
	draftDefinitions.RUnlock()
	if remaining != 0 {
		t.Fatalf("draft overlay leaked %d entries", remaining)
	}
}

func BenchmarkValidateDefinitionRender(b *testing.B) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	var d v1alpha1.AgentDefinition
	for _, seed := range agentseeds.Seeds() {
		if seed.ID == "opencode" {
			_ = yaml.Unmarshal([]byte(seed.YAML), &d)
			break
		}
	}
	d.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue}}
	p, _ := newTestProvisionerNP(b, "none", "open", "auto", false)
	p.SetDefinitionClient(c, "agenthive")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if errs := p.ValidateDefinitionRender(context.Background(), &d); len(errs) > 0 {
			b.Fatal(errs)
		}
	}
}
