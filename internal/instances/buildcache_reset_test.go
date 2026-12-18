package instances

import (
	"context"
	"errors"
	"fmt"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestResetBuildCacheResourceOrderAndRequest(t *testing.T) {
	ctx := context.Background()
	const id, ns = "bcdfghjklmnp", "hive-bcdfghjklmnp"
	dyn := newFakeDynamic()
	kube := fake.NewSimpleClientset(&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: ns + "-buildkitd", Namespace: ns + "-build"}}, &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: ns + "-buildkitd-cache", Namespace: ns + "-build"}})
	store := NewStore(kube, dyn, "agenthive")
	spec := StoredSpec{ID: id, Name: "reset-test", Namespace: ns, Mode: "persistent", AgentType: AgentOpenCode, BuildkitEnabled: true, RequestID: "old"}
	if err := store.Reserve(ctx, spec, "old"); err != nil {
		t.Fatal(err)
	}
	var events []string
	kube.PrependReactor("*", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
		events = append(events, fmt.Sprintf("kube-%s-%s", action.GetVerb(), action.GetResource().Resource))
		return false, nil, nil
	})
	dyn.PrependReactor("*", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
		events = append(events, fmt.Sprintf("store-%s", action.GetVerb()))
		return false, nil, nil
	})
	p := &Provisioner{k8s: kube, store: store}
	if err := p.resetBuildCacheResources(ctx, spec); err != nil {
		t.Fatal(err)
	}
	dep, err := kube.AppsV1().Deployments(ns+"-build").Get(ctx, ns+"-buildkitd", metav1.GetOptions{})
	if err != nil || dep.Spec.Replicas == nil || *dep.Spec.Replicas != 0 {
		t.Fatalf("buildkitd replicas = %v, err=%v; want zero", dep.Spec.Replicas, err)
	}
	if _, err := kube.CoreV1().PersistentVolumeClaims(ns+"-build").Get(ctx, ns+"-buildkitd-cache", metav1.GetOptions{}); err == nil {
		t.Fatal("cache PVC remains after reset")
	}
	updated, err := store.GetByID(ctx, id)
	if err != nil || updated.RequestID == "old" || updated.RequestID == "" {
		t.Fatalf("request ID = %q, err=%v; want a new request", updated.RequestID, err)
	}
	updateIndex, podsIndex, deleteIndex, saveIndex := -1, -1, -1, -1
	for i, event := range events {
		if event == "kube-update-deployments" {
			updateIndex = i
		}
		if event == "kube-list-pods" {
			podsIndex = i
		}
		if event == "kube-delete-persistentvolumeclaims" {
			deleteIndex = i
		}
		if event == "store-patch" {
			saveIndex = i
		}
	}
	if updateIndex < 0 || podsIndex < 0 || deleteIndex < 0 || saveIndex < 0 || !(updateIndex < podsIndex && podsIndex < deleteIndex && deleteIndex < saveIndex) {
		t.Fatalf("expected scale down, pod check, PVC delete, request save order; events = %v", events)
	}
}

func TestResetBuildCacheRefusals(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		edit func(*StoredSpec)
		want error
	}{
		{"buildkit off", func(s *StoredSpec) { s.BuildkitEnabled = false }, ErrBuildCacheUnavailable},
		{"external buildkit", func(s *StoredSpec) { s.Env = []EnvVar{{Name: "BUILDKIT_HOST", Value: "tcp://builder"}} }, ErrBuildCacheUnavailable},
		{"stopped", func(s *StoredSpec) { s.Stopped = true }, ErrBuildCacheUnavailable},
		{"backup", func(s *StoredSpec) { s.Backup = &BackupState{} }, ErrBuildCacheUnavailable},
		{"restore hold", func(s *StoredSpec) { s.Restored = "pending" }, ErrRestoreHold},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := StoredSpec{ID: "bcdfghjklmnp", Name: "reset-test", Namespace: "hive-bcdfghjklmnp", Mode: "persistent", AgentType: AgentOpenCode, BuildkitEnabled: true}
			tc.edit(&spec)
			kube := fake.NewSimpleClientset()
			store := NewStore(kube, newFakeDynamic(), "agenthive")
			if err := store.Reserve(ctx, spec, "req"); err != nil {
				t.Fatal(err)
			}
			if tc.name == "backup" || tc.name == "restore hold" {
				cr, err := store.GetCR(ctx, spec.ID)
				if err != nil {
					t.Fatal(err)
				}
				if cr.Annotations == nil {
					cr.Annotations = map[string]string{}
				}
				if tc.name == "backup" {
					cr.Annotations[backupAnnotation] = "{}"
				} else {
					cr.Annotations["agenthive.io/restored"] = "pending"
				}
				u, err := toUnstructured(cr)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := store.crs().Update(ctx, u, metav1.UpdateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			p := &Provisioner{k8s: kube, store: store}
			_, err := p.ResetBuildCache(ctx, spec.ID)
			if !errors.Is(err, tc.want) {
				t.Fatalf("ResetBuildCache error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestResetBuildCacheRefusesConcurrentReset(t *testing.T) {
	ctx := context.Background()
	kube := fake.NewSimpleClientset()
	store := NewStore(kube, newFakeDynamic(), "agenthive")
	spec := StoredSpec{ID: "bcdfghjklmnp", Name: "reset-test", Namespace: "hive-bcdfghjklmnp", Mode: "persistent", AgentType: AgentOpenCode, BuildkitEnabled: true}
	if err := store.Reserve(ctx, spec, "req"); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{k8s: kube, store: store}
	p.buildCacheResets.Store(spec.ID, struct{}{})
	if _, err := p.ResetBuildCache(ctx, spec.ID); !errors.Is(err, ErrBuildCacheResetting) {
		t.Fatalf("ResetBuildCache error = %v, want %v", err, ErrBuildCacheResetting)
	}
}
