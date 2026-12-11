package instances

import (
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestValidateAgentDefinitionMode(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()

	// ---- Custom definition with modes: [task] ----
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}

	// Mark all seeded definitions as valid
	var defs v1alpha1.AgentDefinitionList
	if err := c.List(ctx, &defs, client.InNamespace("agenthive")); err != nil {
		t.Fatal(err)
	}
	for i := range defs.Items {
		d := &defs.Items[i]
		d.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
		if err := c.Status().Update(ctx, d); err != nil {
			t.Fatalf("mark %s valid: %v", d.Name, err)
		}
	}

	// Create a custom definition that only supports task mode
	taskOnly := v1alpha1.AgentDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: "task-only-agent", Namespace: "agenthive"},
		Spec: v1alpha1.AgentDefinitionSpec{
			DisplayName: "Task Only Agent",
			Adapter:     "custom",
			Modes:       []string{"task"},
			User:        v1alpha1.AgentUserSpec{Name: "user", Home: "/home/user"},
			Paths: v1alpha1.AgentPathsSpec{
				Config:  "/home/user/.config",
				Data:    "/home/user/.data",
				Uploads: "/home/user/.uploads",
			},
			SaveConfig: v1alpha1.AgentSaveConfigSpec{},
		},
	}
	if err := c.Create(ctx, &taskOnly); err != nil {
		t.Fatal(err)
	}
	taskOnly.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	if err := c.Status().Update(ctx, &taskOnly); err != nil {
		t.Fatal(err)
	}

	p := &Provisioner{}
	p.SetDefinitionClient(c, "agenthive")

	t.Run("custom task-only agent rejected in persistent mode", func(t *testing.T) {
		err := p.validateAgentDefinitionMode(ctx, "task-only-agent", "persistent")
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "Task Only Agent") {
			t.Fatalf("error should contain display name: %v", err)
		}
		if !strings.Contains(err.Error(), "persistent") {
			t.Fatalf("error should mention rejected mode: %v", err)
		}
		if !strings.Contains(err.Error(), "task") {
			t.Fatalf("error should list supported modes: %v", err)
		}
	})

	t.Run("custom task-only agent accepted in task mode", func(t *testing.T) {
		if err := p.validateAgentDefinitionMode(ctx, "task-only-agent", "task"); err != nil {
			t.Fatalf("task mode should be accepted: %v", err)
		}
	})

	t.Run("built-in agents accept both modes", func(t *testing.T) {
		for _, agentType := range []AgentType{"opencode", "claude", "codex", "pi"} {
			for _, mode := range []string{"persistent", "task"} {
				if err := p.validateAgentDefinitionMode(ctx, agentType, mode); err != nil {
					t.Errorf("%s %s: %v", agentType, mode, err)
				}
			}
		}
	})

	t.Run("missing definition returns nil (backward compatible)", func(t *testing.T) {
		if err := p.validateAgentDefinitionMode(ctx, "nonexistent-agent", "persistent"); err != nil {
			t.Fatalf("missing definition should return nil: %v", err)
		}
	})

	t.Run("empty modes accepts all (backward compatible)", func(t *testing.T) {
		noModes := v1alpha1.AgentDefinition{
			ObjectMeta: metav1.ObjectMeta{Name: "no-modes-agent", Namespace: "agenthive"},
			Spec: v1alpha1.AgentDefinitionSpec{
				DisplayName: "No Modes",
				Adapter:     "custom",
				Modes:       []string{},
				User:        v1alpha1.AgentUserSpec{Name: "user", Home: "/home/user"},
				Paths: v1alpha1.AgentPathsSpec{
					Config:  "/home/user/.config",
					Data:    "/home/user/.data",
					Uploads: "/home/user/.uploads",
				},
			},
		}
		if err := c.Create(ctx, &noModes); err != nil {
			t.Fatal(err)
		}
		noModes.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
		if err := c.Status().Update(ctx, &noModes); err != nil {
			t.Fatal(err)
		}
		if err := p.validateAgentDefinitionMode(ctx, "no-modes-agent", "persistent"); err != nil {
			t.Fatalf("empty modes should accept persistent: %v", err)
		}
		if err := p.validateAgentDefinitionMode(ctx, "no-modes-agent", "task"); err != nil {
			t.Fatalf("empty modes should accept task: %v", err)
		}
	})

	t.Run("provisioner with no definition client returns nil", func(t *testing.T) {
		pNil := &Provisioner{}
		if err := pNil.validateAgentDefinitionMode(ctx, "any-agent", "persistent"); err != nil {
			t.Fatalf("nil definition client should return nil: %v", err)
		}
	})
}

func TestUpdateAfterModeNarrowing(t *testing.T) {
	// An existing agent keeps working (Update succeeds) after its definition's
	// modes are narrowed to [task]. Update does not re-validate the mode,
	// so a persistent-mode agent whose definition was narrowed should still
	// be editable.
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()

	// Create a custom definition that supports both modes initially.
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}

	var defs v1alpha1.AgentDefinitionList
	if err := c.List(ctx, &defs, client.InNamespace("agenthive")); err != nil {
		t.Fatal(err)
	}
	for i := range defs.Items {
		d := &defs.Items[i]
		d.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
		if err := c.Status().Update(ctx, d); err != nil {
			t.Fatalf("mark %s valid: %v", d.Name, err)
		}
	}

	customDef := v1alpha1.AgentDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: "narrowed-agent", Namespace: "agenthive"},
		Spec: v1alpha1.AgentDefinitionSpec{
			DisplayName: "Narrowed Agent",
			Adapter:     "custom",
			Modes:       []string{"persistent", "task"},
			User:        v1alpha1.AgentUserSpec{Name: "user", Home: "/home/user"},
			Paths: v1alpha1.AgentPathsSpec{
				Config:  "/home/user/.config",
				Data:    "/home/user/.data",
				Uploads: "/home/user/.uploads",
			},
		},
	}
	if err := c.Create(ctx, &customDef); err != nil {
		t.Fatal(err)
	}
	customDef.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	if err := c.Status().Update(ctx, &customDef); err != nil {
		t.Fatal(err)
	}

	// Narrow the definition to only task mode.
	customDef.Spec.Modes = []string{"task"}
	if err := c.Update(ctx, &customDef); err != nil {
		t.Fatal(err)
	}

	p := &Provisioner{}
	p.SetDefinitionClient(c, "agenthive")

	// validateAgentDefinitionMode is NOT called in the Update path,
	// so a persistent agent with a now-task-only definition can still be
	// validated by the Update's own check (validateAgentDefinition only
	// checks the definition exists and is valid).
	// This test verifies the helper itself: the narrowed definition still
	// validates as existing and valid.
	if err := p.validateAgentDefinition(ctx, "narrowed-agent"); err != nil {
		t.Fatalf("validateAgentDefinition should succeed for narrowed definition: %v", err)
	}

	// The mode check would reject a NEW persistent creation, confirming the
	// definition was narrowed.
	err := p.validateAgentDefinitionMode(ctx, "narrowed-agent", "persistent")
	if err == nil {
		t.Fatal("expected mode validation error for persistent mode with narrowed definition")
	}
	if !strings.Contains(err.Error(), "Narrowed Agent") {
		t.Fatalf("error should mention agent: %v", err)
	}
}
