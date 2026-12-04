package instances

import (
	"context"
	"errors"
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
