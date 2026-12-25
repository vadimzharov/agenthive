package instances

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestNodeSchedulingCreateUpdateLifecycle covers the stored values through
// Create, Update (edit) and UpdateInstance (the Update action), with the
// admin setting on and then off (issue #793).
func TestNodeSchedulingCreateUpdateLifecycle(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	go fakeController(ctx, p.store)

	if err := p.agentSettings.SetAllowNodeScheduling(ctx, true); err != nil {
		t.Fatal(err)
	}
	selector := map[string]string{"pool.example.com/type": "agents"}
	tolerations := []Toleration{{Key: "dedicated", Operator: "Equal", Value: "agents", Effect: "NoSchedule"}}

	// Setting on: Create stores the values.
	inst, err := p.Create(ctx, CreateRequest{Name: "sched", AgentType: "claude", NodeSelector: selector, Tolerations: tolerations}, true)
	if err != nil {
		t.Fatalf("Create with node scheduling: %v", err)
	}
	if !reflect.DeepEqual(inst.Spec.NodeSelector, selector) || !reflect.DeepEqual(inst.Spec.Tolerations, tolerations) {
		t.Fatalf("stored nodeSelector=%v tolerations=%v, want %v %v", inst.Spec.NodeSelector, inst.Spec.Tolerations, selector, tolerations)
	}
	id := inst.Spec.ID

	// Setting on: invalid values are rejected on edit.
	bad := map[string]string{"bad key!": "x"}
	if _, err := p.Update(ctx, id, UpdateRequest{NodeSelector: &bad}, true); err == nil {
		t.Fatal("Update with an invalid nodeSelector key succeeded")
	}

	// Setting on: an edit that omits the fields keeps them.
	updated, err := p.Update(ctx, id, UpdateRequest{}, true)
	if err != nil {
		t.Fatalf("Update without scheduling fields: %v", err)
	}
	if !reflect.DeepEqual(updated.Spec.NodeSelector, selector) {
		t.Fatalf("nodeSelector after omitted-field edit = %v, want %v", updated.Spec.NodeSelector, selector)
	}

	// Setting off: an edit that sets values is rejected.
	if err := p.agentSettings.SetAllowNodeScheduling(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Update(ctx, id, UpdateRequest{NodeSelector: &selector}, true); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("Update with values while disabled: err=%v, want not allowed", err)
	}
	if _, err := p.Update(ctx, id, UpdateRequest{Tolerations: tolerations}, true); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("Update with tolerations while disabled: err=%v, want not allowed", err)
	}

	// Setting off: an edit without values succeeds and clears what was stored.
	cleared, err := p.Update(ctx, id, UpdateRequest{}, true)
	if err != nil {
		t.Fatalf("Update without values while disabled: %v", err)
	}
	if len(cleared.Spec.NodeSelector) != 0 || len(cleared.Spec.Tolerations) != 0 {
		t.Fatalf("after edit while disabled: nodeSelector=%v tolerations=%v, want both cleared", cleared.Spec.NodeSelector, cleared.Spec.Tolerations)
	}

	// The Update action (UpdateInstance) also clears stored values while off.
	if err := p.agentSettings.SetAllowNodeScheduling(ctx, true); err != nil {
		t.Fatal(err)
	}
	second, err := p.Create(ctx, CreateRequest{Name: "sched-action", AgentType: "claude", NodeSelector: selector, Tolerations: tolerations}, true)
	if err != nil {
		t.Fatalf("second Create: %v", err)
	}
	if err := p.agentSettings.SetAllowNodeScheduling(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpdateInstance(ctx, second.Spec.ID, false); err != nil {
		t.Fatalf("UpdateInstance while disabled: %v", err)
	}
	stored, err := p.store.GetByID(ctx, second.Spec.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if len(stored.NodeSelector) != 0 || len(stored.Tolerations) != 0 {
		t.Fatalf("after Update action while disabled: nodeSelector=%v tolerations=%v, want both cleared", stored.NodeSelector, stored.Tolerations)
	}
}

func TestBackupRestoreCreateKeepsLabelsWhenToggleOff(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	labels := map[string]string{"team": "payments"}
	if err := p.agentSettings.SetAllowCustomPodLabels(ctx, true); err != nil {
		t.Fatal(err)
	}
	on, err := p.Create(ctx, CreateRequest{Name: "restore-labels-on", AgentType: "claude", Labels: labels, backupFill: "restore-test"}, false)
	if err != nil || !reflect.DeepEqual(on.Spec.Labels, labels) {
		t.Fatalf("restore create with setting on: instance=%v err=%v", on, err)
	}
	if err := p.agentSettings.SetAllowCustomPodLabels(ctx, false); err != nil {
		t.Fatal(err)
	}
	inst, err := p.Create(ctx, CreateRequest{Name: "restore-labels-off", AgentType: "claude", Labels: labels, backupFill: "restore-test"}, false)
	if err != nil {
		t.Fatalf("restore create with labels while toggle is off: %v", err)
	}
	if !reflect.DeepEqual(inst.Spec.Labels, labels) {
		t.Fatalf("stored labels = %v, want %v", inst.Spec.Labels, labels)
	}
	_, err = p.Create(ctx, CreateRequest{Name: "restore-reserved", AgentType: "claude", Labels: map[string]string{"x.kubernetes.io/team": "payments"}, backupFill: "restore-test"}, false)
	if err == nil || !strings.Contains(err.Error(), "reserved domain") {
		t.Fatalf("reserved restore label error = %v", err)
	}
}

func TestCustomLabelsCreateAndUpdatePresence(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	go fakeController(ctx, p.store)
	if err := p.agentSettings.SetAllowCustomPodLabels(ctx, true); err != nil {
		t.Fatal(err)
	}

	labels := map[string]string{"team": "payments"}
	inst, err := p.Create(ctx, CreateRequest{Name: "labels", AgentType: "claude", Labels: labels}, true)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !reflect.DeepEqual(inst.Spec.Labels, labels) {
		t.Fatalf("created labels = %v, want %v", inst.Spec.Labels, labels)
	}

	kept, err := p.Update(ctx, inst.Spec.ID, UpdateRequest{}, true)
	if err != nil {
		t.Fatalf("Update with labels omitted: %v", err)
	}
	if !reflect.DeepEqual(kept.Spec.Labels, labels) {
		t.Fatalf("omitted labels = %v, want %v", kept.Spec.Labels, labels)
	}

	empty := map[string]string{}
	cleared, err := p.Update(ctx, inst.Spec.ID, UpdateRequest{Labels: &empty}, true)
	if err != nil {
		t.Fatalf("Update with empty labels: %v", err)
	}
	if len(cleared.Spec.Labels) != 0 {
		t.Fatalf("empty labels update left %v", cleared.Spec.Labels)
	}
}

func TestCustomLabelsTogglePreservesStoredLabelsOnUnrelatedEdit(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	go fakeController(ctx, p.store)

	labels := map[string]string{"team": "payments"}
	if err := p.agentSettings.SetAllowCustomPodLabels(ctx, true); err != nil {
		t.Fatal(err)
	}
	inst, err := p.Create(ctx, CreateRequest{Name: "labels-toggle", AgentType: "claude", Labels: labels}, true)
	if err != nil {
		t.Fatalf("Create with setting on: %v", err)
	}
	if err := p.agentSettings.SetAllowCustomPodLabels(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Create(ctx, CreateRequest{Name: "labels-disabled", AgentType: "claude", Labels: labels}, true); err == nil || !strings.Contains(err.Error(), "disabled in Settings") {
		t.Fatalf("Create with setting off: err=%v, want disabled error", err)
	}
	if _, err := p.Update(ctx, inst.Spec.ID, UpdateRequest{Labels: &labels}, true); err == nil || !strings.Contains(err.Error(), "disabled in Settings") {
		t.Fatalf("Update with non-empty labels while off: err=%v, want disabled error", err)
	}
	updated, err := p.Update(ctx, inst.Spec.ID, UpdateRequest{Tags: []string{"edited"}}, true)
	if err != nil {
		t.Fatalf("unrelated edit while setting off: %v", err)
	}
	if !reflect.DeepEqual(updated.Spec.Labels, labels) {
		t.Fatalf("unrelated edit changed stored labels to %v", updated.Spec.Labels)
	}
}
