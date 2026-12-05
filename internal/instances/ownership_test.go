package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

func newOwnershipTestStore() *Store {
	return NewStore(fake.NewSimpleClientset(), newFakeDynamic(), "agenthive")
}

// TestMigrateNameClaimsBackfillOwner: migration backfills empty owner to "none:".
func TestMigrateNameClaimsBackfillOwner(t *testing.T) {
	store := newOwnershipTestStore()
	ctx := context.Background()

	spec := StoredSpec{
		Name:      "oldinst",
		ID:        "bcdfghjklmnp",
		Namespace: "hive-bcdfghjklmnp",
		Mode:      "persistent",
		AgentType: AgentOpenCode,
		Owner:     "",
	}
	if err := store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}

	if err := store.MigrateNameClaims(ctx); err != nil {
		t.Fatalf("migration: %v", err)
	}

	updated, err := store.Get(ctx, "oldinst")
	if err != nil {
		t.Fatalf("get after migration: %v", err)
	}
	if updated.Owner != "none:" {
		t.Errorf("owner = %q, want none:", updated.Owner)
	}
}

// TestMigrateNameClaimsCreatesPerOwnerClaim: migration creates per-owner claims.
func TestMigrateNameClaimsCreatesPerOwnerClaim(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, "agenthive")
	ctx := context.Background()

	spec := StoredSpec{
		Name:      "oldinst",
		ID:        "bcdfghjklmnp",
		Namespace: "hive-bcdfghjklmnp",
		Mode:      "persistent",
		AgentType: AgentOpenCode,
		Owner:     "",
	}
	if err := store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}

	if err := store.MigrateNameClaims(ctx); err != nil {
		t.Fatalf("migration: %v", err)
	}

	// Verify new per-owner claim exists.
	newClaimName := ownerNameClaimName(ownerKey("none:"), "oldinst")
	claim, err := k8s.CoreV1().ConfigMaps("agenthive").Get(ctx, newClaimName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("new claim %q should exist: %v", newClaimName, err)
	}
	if claim.Data["id"] != "bcdfghjklmnp" {
		t.Errorf("claim data = %v, want id=bcdfghjklmnp", claim.Data)
	}
}

// TestMigrateNameClaimsIdempotent: second run changes nothing.
func TestMigrateNameClaimsIdempotent(t *testing.T) {
	store := newOwnershipTestStore()
	ctx := context.Background()

	spec := StoredSpec{
		Name:      "oldinst",
		ID:        "bcdfghjklmnp",
		Namespace: "hive-bcdfghjklmnp",
		Mode:      "persistent",
		AgentType: AgentOpenCode,
		Owner:     "",
	}
	if err := store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}

	if err := store.MigrateNameClaims(ctx); err != nil {
		t.Fatalf("first migration: %v", err)
	}

	if err := store.MigrateNameClaims(ctx); err != nil {
		t.Errorf("second migration: want nil error, got %v", err)
	}

	// Owner should still be "none:" (not changed again).
	updated, err := store.Get(ctx, "oldinst")
	if err != nil {
		t.Fatalf("get after second migration: %v", err)
	}
	if updated.Owner != "none:" {
		t.Errorf("owner = %q, want none:", updated.Owner)
	}
}

// TestMigrateNameClaimsOldClaimPreserved: manually-created old-format claims
// are not deleted by migration (they're kept for backward compatibility).
func TestMigrateNameClaimsOldClaimPreserved(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, "agenthive")
	ctx := context.Background()

	spec := StoredSpec{
		Name:      "oldinst2",
		ID:        "qrstvwxz2456",
		Namespace: "hive-qrstvwxz2456",
		Mode:      "persistent",
		AgentType: AgentOpenCode,
		Owner:     "",
	}
	if err := store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}

	// Manually create an old-format claim to simulate pre-migration state.
	oldClaim := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      nameClaimName("oldinst2"),
			Namespace: "agenthive",
			Labels:    map[string]string{nameClaimLabel: "true"},
		},
		Data: map[string]string{nameClaimIDKey: "qrstvwxz2456"},
	}
	_, err := k8s.CoreV1().ConfigMaps("agenthive").Create(ctx, oldClaim, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create old claim: %v", err)
	}

	if err := store.MigrateNameClaims(ctx); err != nil {
		t.Fatalf("migration: %v", err)
	}

	// Old-format claim should still exist (migration doesn't delete old claims).
	_, err = k8s.CoreV1().ConfigMaps("agenthive").Get(ctx, nameClaimName("oldinst2"), metav1.GetOptions{})
	if err != nil {
		t.Errorf("old-format claim should still exist: %v", err)
	}
}

// TestNameClaimRaceDifferentOwners: two owners creating the same name concurrently
// both succeed (separate per-owner claims).
func TestNameClaimRaceDifferentOwners(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, "agenthive")
	ctx := context.Background()

	var wg sync.WaitGroup
	results := make([]error, 2)
	owners := []string{"local:alice", "local:bob"}
	ids := []string{"bcdfghjklmnp", "qrstvwxz2456"}

	for i := range owners {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := StoredSpec{
				Name:      "shared",
				ID:        ids[i],
				Namespace: "hive-" + ids[i],
				Mode:      "persistent",
				AgentType: AgentOpenCode,
				Owner:     owners[i],
			}
			results[i] = store.Reserve(ctx, s, "req1")
		}(i)
	}
	wg.Wait()

	for i, err := range results {
		if err != nil {
			t.Errorf("owner %q: reserve failed: %v", owners[i], err)
		}
	}
}

// TestNameClaimRaceSameOwner: same owner creating the same name concurrently
// -> exactly one succeeds, the other gets AlreadyExists.
func TestNameClaimRaceSameOwner(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, "agenthive")
	ctx := context.Background()

	var wg sync.WaitGroup
	results := make([]error, 2)
	ids := []string{"bcdfghjklmnp", "qrstvwxz2456"}

	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := StoredSpec{
				Name:      "shared",
				ID:        ids[i],
				Namespace: "hive-" + ids[i],
				Mode:      "persistent",
				AgentType: AgentOpenCode,
				Owner:     "local:alice",
			}
			results[i] = store.Reserve(ctx, s, "req1")
		}(i)
	}
	wg.Wait()

	wins, conflicts := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrAlreadyExists):
			conflicts++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Errorf("same-owner race: wins=%d conflicts=%d, want 1/1", wins, conflicts)
	}
}

// TestGetByOwnerAndName resolves name alias by owner.
func TestGetByOwnerAndName(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, "agenthive")
	prov := NewProvisioner(k8s, nil, nil, nil, store, nil, nil, nil, ProvisionerConfig{}, nil)
	ctx := context.Background()

	spec := StoredSpec{
		Name:      "myinst",
		ID:        "bcdfghjklmnp",
		Namespace: "hive-bcdfghjklmnp",
		Mode:      "persistent",
		AgentType: AgentOpenCode,
		Owner:     "local:alice",
	}
	if err := store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}

	// Alice can find by name.
	got, err := prov.GetByOwnerAndName(ctx, "local:alice", "myinst")
	if err != nil {
		t.Fatalf("alice lookup: %v", err)
	}
	if got.Name != "myinst" {
		t.Errorf("name = %q, want myinst", got.Name)
	}

	// Bob cannot find by name.
	_, err = prov.GetByOwnerAndName(ctx, "local:bob", "myinst")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("bob lookup: want ErrNotFound, got %v", err)
	}
}

func TestConcurrentChildCreatesRespectLastSlot(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, "agenthive")
	prov := NewProvisioner(k8s, dyn, nil, nil, store, nil, nil, nil, ProvisionerConfig{}, nil)
	ctx := context.Background()
	parentID := "bcdfghjklmnp"
	parent := StoredSpec{ID: parentID, Name: "parent", Namespace: "hive-" + parentID, Owner: "local:alice", Mode: "persistent", AgentType: AgentOpenCode,
		Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"maxChildren":2}`)}}
	if err := store.Reserve(ctx, parent, "parent-req"); err != nil {
		t.Fatal(err)
	}
	child := StoredSpec{ID: "bcdfghjklmnq", Name: "existing", Namespace: "hive-bcdfghjklmnq", Owner: "local:alice", ParentID: parentID, Mode: "persistent", AgentType: AgentOpenCode}
	if err := store.Reserve(ctx, child, "child-req"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var successes atomic.Int32
	errs := make(chan error, 2)
	for i, id := range []string{"bcdfghjklmnr", "bcdfghjklmns"} {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			release, err := prov.lockChildCreate(ctx, parentID)
			if err != nil {
				errs <- err
				return
			}
			defer release()
			err = store.Reserve(ctx, StoredSpec{ID: id, Name: fmt.Sprintf("new-%d", i), Namespace: "hive-" + id, Owner: "local:alice", ParentID: parentID, Mode: "persistent", AgentType: AgentOpenCode}, fmt.Sprintf("req-%d", i))
			if err != nil {
				errs <- err
				return
			}
			successes.Add(1)
		}(i, id)
	}
	wg.Wait()
	close(errs)
	var limitErrors int
	for err := range errs {
		if errors.Is(err, ErrChildLimit) {
			limitErrors++
		} else {
			t.Errorf("concurrent create error: %v", err)
		}
	}
	if successes.Load() != 1 || limitErrors != 1 {
		t.Fatalf("successes=%d limit errors=%d; want one each", successes.Load(), limitErrors)
	}
}

func TestTransferOwnerMovesChildrenAndRollsBackPartialFailure(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{agentInstanceGVR: "AgentInstanceList"})
	dyn.PrependReactor("patch", "*", func(a clienttesting.Action) (bool, runtime.Object, error) {
		if patch, ok := a.(clienttesting.PatchAction); ok && patch.GetName() == "bcdfghjklmnq" {
			return true, nil, apierrors.NewInternalError(errors.New("simulated child transfer failure"))
		}
		return false, nil, nil
	})
	store := NewStore(k8s, dyn, "agenthive")
	prov := NewProvisioner(k8s, dyn, nil, nil, store, nil, nil, nil, ProvisionerConfig{}, nil)
	ctx := context.Background()
	parentID, childID := "bcdfghjklmnp", "bcdfghjklmnq"
	for _, spec := range []StoredSpec{
		{ID: parentID, Name: "parent", Namespace: "hive-" + parentID, Owner: "local:alice", Mode: "persistent", AgentType: AgentOpenCode},
		{ID: childID, Name: "child", Namespace: "hive-" + childID, Owner: "local:alice", ParentID: parentID, Mode: "persistent", AgentType: AgentOpenCode},
	} {
		if err := store.Reserve(ctx, spec, "req-"+spec.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := prov.TransferOwner(ctx, parentID, "local:bob"); err == nil {
		t.Fatal("transfer should fail when child update fails")
	}
	for _, id := range []string{parentID, childID} {
		got, err := prov.GetStoredSpecByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Owner != "local:alice" {
			t.Errorf("instance %s owner=%q after rollback, want local:alice", id, got.Owner)
		}
	}
}

func TestTransferOwnerPreservesTagLabels(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{agentInstanceGVR: "AgentInstanceList"})
	store := NewStore(k8s, dyn, "agenthive")
	prov := NewProvisioner(k8s, dyn, nil, nil, store, nil, nil, nil, ProvisionerConfig{}, nil)
	spec := StoredSpec{ID: "bcdfghjklmnp", Name: "tagged", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", Mode: "persistent", AgentType: AgentOpenCode, Tags: []string{"team:payments", "experimental"}}
	if err := store.Reserve(context.Background(), spec, "request-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := prov.TransferOwner(context.Background(), spec.ID, "local:bob"); err != nil {
		t.Fatal(err)
	}
	cr, err := store.GetCR(context.Background(), spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Labels["tag.agenthive.io/team"] != "payments" || cr.Labels["tag.agenthive.io/experimental"] != "" {
		t.Fatalf("owner transfer lost tag labels: %#v", cr.Labels)
	}
}

// TestTransferOwnerRollbackOnCRFailure: when the CR update fails, the new
// claim is rolled back and the old owner/claim are intact.
func TestTransferOwnerRollbackOnCRFailure(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVR: "AgentInstanceList"})

	// Reactor: fail PATCH on AgentInstance CRs.
	dyn.PrependReactor("patch", "*", func(a clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewInternalError(errors.New("simulated CR update failure"))
	})

	store := NewStore(k8s, dyn, "agenthive")
	prov := NewProvisioner(k8s, nil, nil, nil, store, nil, nil, nil, ProvisionerConfig{}, nil)
	ctx := context.Background()

	spec := StoredSpec{
		Name:      "inst",
		ID:        "bcdfghjklmnp",
		Namespace: "hive-bcdfghjklmnp",
		Mode:      "persistent",
		AgentType: AgentOpenCode,
		Owner:     "local:alice",
	}
	if err := store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}

	// Record old claim existence.
	oldClaimName := ownerNameClaimName(ownerKey("local:alice"), "inst")
	_, err := k8s.CoreV1().ConfigMaps("agenthive").Get(ctx, oldClaimName, metav1.GetOptions{})
	oldClaimExists := err == nil

	// Transfer should fail (CR update fails).
	_, err = prov.TransferOwner(ctx, "bcdfghjklmnp", "local:bob")
	if err == nil {
		t.Fatal("TransferOwner should fail when CR update fails")
	}

	// New claim should be rolled back.
	newClaimName := ownerNameClaimName(ownerKey("local:bob"), "inst")
	_, err = k8s.CoreV1().ConfigMaps("agenthive").Get(ctx, newClaimName, metav1.GetOptions{})
	if err == nil {
		t.Error("new claim should be rolled back (deleted)")
	}

	// Old claim should still exist.
	if oldClaimExists {
		_, err = k8s.CoreV1().ConfigMaps("agenthive").Get(ctx, oldClaimName, metav1.GetOptions{})
		if err != nil {
			t.Errorf("old claim should still exist: %v", err)
		}
	}

	// Owner should be unchanged.
	updated, err := store.Get(ctx, "inst")
	if err != nil {
		t.Fatalf("get after failed transfer: %v", err)
	}
	if updated.Owner != "local:alice" {
		t.Errorf("owner = %q, want local:alice", updated.Owner)
	}
}

// Suppress unused import
var _ = corev1.ConfigMap{}

// Deleting an instance must free exactly its own claims: with per-owner
// names another owner can hold a claim for the same name, and an instance
// from before #226 has both the old global claim and its per-owner one.
// Before the fix, FinalizeRecord found "the" claim by name alone, so it
// could pick another owner's claim (and skip it), and for migrated
// instances it removed only the old claim -- leaking the per-owner claim
// and keeping the name taken. Seen live on k8s-03 after a transfer.
func TestFinalizeRecordReleasesOwnClaims(t *testing.T) {
	store := newOwnershipTestStore()
	ctx := context.Background()
	cms := store.client.CoreV1().ConfigMaps("agenthive")
	exists := func(name string) bool {
		_, err := cms.Get(ctx, name, metav1.GetOptions{})
		return err == nil
	}
	finalize := func(id string) {
		t.Helper()
		cr, err := store.GetCR(ctx, id)
		if err != nil {
			t.Fatalf("GetCR %s: %v", id, err)
		}
		if err := store.FinalizeRecord(ctx, cr); err != nil {
			t.Fatalf("FinalizeRecord %s: %v", id, err)
		}
	}
	reserve := func(name, id, owner string) {
		t.Helper()
		spec := StoredSpec{Name: name, ID: id, Namespace: "hive-" + id, Mode: "persistent", AgentType: AgentOpenCode, Owner: owner}
		if err := store.Reserve(ctx, spec, "req1"); err != nil {
			t.Fatalf("reserve %s/%s: %v", owner, name, err)
		}
	}

	// Two owners, same name: deleting one keeps the other's claim.
	reserve("dup", "bcdfghjklmnp", "local:alice")
	reserve("dup", "qrstvwxz2456", "local:bob")
	aliceClaim := ownerNameClaimName(ownerKey("local:alice"), "dup")
	bobClaim := ownerNameClaimName(ownerKey("local:bob"), "dup")
	finalize("qrstvwxz2456")
	if exists(bobClaim) {
		t.Errorf("bob's claim %s survived bob's delete", bobClaim)
	}
	if !exists(aliceClaim) {
		t.Errorf("alice's claim %s was removed by bob's delete", aliceClaim)
	}
	finalize("bcdfghjklmnp")
	if exists(aliceClaim) {
		t.Errorf("alice's claim %s survived alice's delete", aliceClaim)
	}

	// A migrated instance: old global claim + per-owner claim, both freed.
	reserve("legacy", "cdfghjklmnpq", "none:")
	old := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: nameClaimName("legacy"), Namespace: "agenthive",
			Labels: map[string]string{instanceNameLabel: "legacy", nameClaimLabel: "true"}},
		Data: map[string]string{nameClaimIDKey: "cdfghjklmnpq"},
	}
	if _, err := cms.Create(ctx, old, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create old claim: %v", err)
	}
	// An old claim naming a different ID is left alone.
	other := old.DeepCopy()
	other.Name, other.Labels[instanceNameLabel], other.Data[nameClaimIDKey] = nameClaimName("legacy2"), "legacy2", "zzzzzzzzzzzz"
	if _, err := cms.Create(ctx, other, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create other claim: %v", err)
	}
	finalize("cdfghjklmnpq")
	if exists(nameClaimName("legacy")) || exists(ownerNameClaimName(ownerKey("none:"), "legacy")) {
		t.Errorf("migrated instance's claims not both released")
	}
	if !exists(nameClaimName("legacy2")) {
		t.Errorf("an unrelated old claim was deleted")
	}

	// The name is free again for the same owner.
	reserve("legacy", "dfghjklmnpqr", "none:")
}
