package instances

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

func TestDeleteParentCascadeProtectedPreflightMakesNoDeletes(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)
	parent := StoredSpec{Name: "parent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:owner"}
	child := StoredSpec{Name: "protected-child", ID: "bcdfghjklmnq", Namespace: "hive-bcdfghjklmnq", ParentID: parent.ID, DeletionProtection: true}
	for i, spec := range []StoredSpec{parent, child} {
		if err := p.store.Reserve(ctx, spec, "request"); err != nil {
			t.Fatalf("reserve %d: %v", i, err)
		}
	}
	_, err := p.DeleteParentCascade(ctx, parent, false, nil)
	if !errors.Is(err, ErrProtectedChildren) || !strings.Contains(err.Error(), child.Name) || !strings.Contains(err.Error(), child.ID) {
		t.Fatalf("DeleteParentCascade error = %v, want named protected-child conflict", err)
	}
	for _, action := range k8s.Actions() {
		if action.GetVerb() == "delete" {
			t.Fatalf("preflight touched cluster with delete action: %v", action)
		}
	}
}

func TestDeleteParentCascadeUsesFreshProtectionAndClearsDeletingMarker(t *testing.T) {
	ctx := context.Background()
	p := newTestProvisioner(t, fake.NewSimpleClientset())
	parent := StoredSpec{Name: "parent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp"}
	if err := p.store.Reserve(ctx, parent, "request"); err != nil {
		t.Fatal(err)
	}
	if err := p.SetDeletionProtection(ctx, parent.ID, true, "test"); err != nil {
		t.Fatal(err)
	}
	// Simulate the stale unprotected spec captured by the delete handler.
	_, err := p.DeleteParentCascade(ctx, parent, false, nil)
	if !errors.Is(err, ErrDeletionProtected) {
		t.Fatalf("DeleteParentCascade error = %v, want ErrDeletionProtected", err)
	}
	if _, deleting := p.parentDeletes.Load(parent.ID); deleting {
		t.Fatal("parent deletion marker remained after refused cascade")
	}
}

func TestCascadeParentDeletePreflightAndOrder(t *testing.T) {
	parent := StoredSpec{ID: "parent"}
	child := StoredSpec{ID: "child", Name: "child", ParentID: parent.ID}
	var calls []string
	listCalls := 0
	_, err := cascadeParentDelete(parent, func() ([]StoredSpec, error) {
		listCalls++
		if listCalls == 1 {
			return []StoredSpec{child}, nil
		}
		return []StoredSpec{child}, nil
	}, func() error { calls = append(calls, "revoke"); return nil }, func(s StoredSpec) error {
		calls = append(calls, "child:"+s.ID)
		return nil
	}, func() (*Instance, error) { calls = append(calls, "parent"); return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls, ","); got != "revoke,child:child,parent" {
		t.Fatalf("cascade order = %s", got)
	}

	child.DeletionProtection = true
	calls = nil
	_, err = cascadeParentDelete(parent, func() ([]StoredSpec, error) { return []StoredSpec{child}, nil }, func() error { calls = append(calls, "revoke"); return nil }, func(StoredSpec) error { calls = append(calls, "child"); return nil }, func() (*Instance, error) { calls = append(calls, "parent"); return nil, nil })
	if !errors.Is(err, ErrProtectedChildren) || !strings.Contains(err.Error(), child.ID) || len(calls) != 0 {
		t.Fatalf("protected preflight error=%v calls=%v", err, calls)
	}
	parent.DeletionProtection = true
	calls = nil
	_, err = cascadeParentDelete(parent, func() ([]StoredSpec, error) { return nil, nil }, func() error { calls = append(calls, "revoke"); return nil }, func(StoredSpec) error { calls = append(calls, "child"); return nil }, func() (*Instance, error) { calls = append(calls, "parent"); return nil, nil })
	if !errors.Is(err, ErrDeletionProtected) || len(calls) != 0 {
		t.Fatalf("protected parent preflight error=%v calls=%v", err, calls)
	}
}

func TestCascadeDeletesChildCreatedAfterPreflightAndStopsForRetry(t *testing.T) {
	parent := StoredSpec{ID: "parent"}
	first := StoredSpec{ID: "first", Name: "first", ParentID: parent.ID}
	newChild := StoredSpec{ID: "late", Name: "late", ParentID: parent.ID}
	children := []StoredSpec{first}
	var removed []string
	parentDeleted := false
	listCalls := 0
	failLate := true
	_, err := cascadeParentDelete(parent, func() ([]StoredSpec, error) {
		listCalls++
		if listCalls == 1 {
			return []StoredSpec{first}, nil // protection preflight
		}
		return children, nil // second list sees concurrent child
	}, func() error { children = append(children, newChild); return nil }, func(child StoredSpec) error {
		if child.ID == newChild.ID && failLate {
			failLate = false
			return fmt.Errorf("temporary child failure")
		}
		removed = append(removed, child.ID)
		return nil
	}, func() (*Instance, error) { parentDeleted = true; return nil, nil })
	if err == nil || parentDeleted {
		t.Fatalf("midway failure err=%v parentDeleted=%v", err, parentDeleted)
	}
	// A retry sees the remaining children; deletes are idempotent, including
	// the already requested first child, and parent deletion follows them.
	_, err = cascadeParentDelete(parent, func() ([]StoredSpec, error) { return children, nil }, func() error { return nil }, func(child StoredSpec) error {
		if !containsID(removed, child.ID) {
			removed = append(removed, child.ID)
		}
		return nil
	}, func() (*Instance, error) { parentDeleted = true; return nil, nil })
	if err != nil || !parentDeleted || !containsID(removed, newChild.ID) {
		t.Fatalf("retry err=%v parentDeleted=%v removed=%v", err, parentDeleted, removed)
	}
}

func containsID(ids []string, id string) bool {
	for _, got := range ids {
		if got == id {
			return true
		}
	}
	return false
}

func TestChildCreateLockRejectsDeletingParent(t *testing.T) {
	ctx := context.Background()
	p := newTestProvisioner(t, fake.NewSimpleClientset())
	parent := StoredSpec{Name: "parent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp"}
	if err := p.store.Reserve(ctx, parent, "request"); err != nil {
		t.Fatal(err)
	}
	cr, err := p.store.GetCR(ctx, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.store.RequestDelete(ctx, cr, "deleting"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.lockChildCreate(ctx, parent.ID); !errors.Is(err, ErrDeleting) {
		t.Fatalf("lockChildCreate error = %v, want ErrDeleting", err)
	}
}
