package imagebuilds

import (
	"context"
	"fmt"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func buildRecord(id, started string) BuildRecord {
	return BuildRecord{ID: id, Recipe: "extend-toolbox", Tag: "extend-toolbox-20261211-1200", Status: BuildPending, StartedBy: "admin", StartedAt: started, JobName: "image-build-" + id}
}

func TestHistoryTrimsNewestFifty(t *testing.T) {
	ctx := context.Background()
	store := NewHistoryStore(fake.NewSimpleClientset(), "agenthive")
	for i := 1; i <= MaxBuildHistory+1; i++ {
		if err := store.Create(ctx, buildRecord(fmt.Sprintf("build-%02d", i), fmt.Sprintf("2026-12-11T12:%02d:00Z", i))); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != MaxBuildHistory {
		t.Fatalf("history has %d records", len(got))
	}
	if _, err := store.Get(ctx, "build-01"); err != ErrBuildNotFound {
		t.Fatalf("oldest record error = %v", err)
	}
	if _, err := store.Get(ctx, "build-51"); err != nil {
		t.Fatalf("newest record missing: %v", err)
	}
}

func TestHistoryUsesOptimisticConcurrency(t *testing.T) {
	ctx := context.Background()
	base := fake.NewSimpleClientset()
	store := NewHistoryStore(base, "agenthive")
	if err := store.Create(ctx, buildRecord("one", "2026-12-11T12:00:00Z")); err != nil {
		t.Fatal(err)
	}
	conflicted := false
	base.PrependReactor("update", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if conflicted {
			return false, nil, nil
		}
		conflicted = true
		return true, nil, apierrors.NewConflict(corev1.Resource("configmaps"), BuildHistoryConfigMapName, fmt.Errorf("conflict"))
	})
	updated, _ := store.Get(ctx, "one")
	updated.Status = BuildRunning
	if err := store.Update(ctx, updated); err != nil {
		t.Fatal(err)
	}
	if !conflicted {
		t.Fatal("expected an optimistic concurrency retry")
	}
}

func TestHistoryStatusTransitionsAreMonotonic(t *testing.T) {
	ctx := context.Background()
	store := NewHistoryStore(fake.NewSimpleClientset(), "agenthive")
	if err := store.Create(ctx, buildRecord("one", "2026-12-11T12:00:00Z")); err != nil {
		t.Fatal(err)
	}
	r, _ := store.Get(ctx, "one")
	r.Status = BuildRunning
	if err := store.Update(ctx, r); err != nil {
		t.Fatal(err)
	}
	r, _ = store.Get(ctx, "one")
	r.Status = BuildSucceeded
	r.Reference = "registry.example/team/tool:tag@sha256:abc"
	r.FinishedAt = "2026-12-11T12:01:00Z"
	if err := store.Update(ctx, r); err != nil {
		t.Fatal(err)
	}
	r.Status = BuildRunning
	if err := store.Update(ctx, r); err == nil {
		t.Fatal("finished build was allowed to return to Running")
	}
}

func TestHistoryConfigMapHasOneJSONRecordPerBuild(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	store := NewHistoryStore(client, "agenthive")
	if err := store.Create(ctx, buildRecord("one", "2026-12-11T12:00:00Z")); err != nil {
		t.Fatal(err)
	}
	cm, err := client.CoreV1().ConfigMaps("agenthive").Get(ctx, BuildHistoryConfigMapName, metav1.GetOptions{})
	if err != nil || len(cm.Data) != 1 {
		t.Fatalf("history ConfigMap = %#v, err %v", cm, err)
	}
}
