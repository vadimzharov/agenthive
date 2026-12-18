package instances

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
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
	kube.PrependReactor("delete", "persistentvolumeclaims", func(action k8stesting.Action) (bool, runtime.Object, error) {
		current, err := store.GetByID(ctx, id)
		if err != nil {
			return true, nil, err
		}
		current.Env = append(current.Env, EnvVar{Name: "RESET_TEST", Value: "preserved"})
		if err := store.SaveSpec(ctx, *current, "concurrent-edit"); err != nil {
			return true, nil, err
		}
		return false, nil, nil
	})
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
	if _, _, err := p.resetBuildCacheResources(ctx, spec); err != nil {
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
	if err != nil || updated.RequestID == "old" || updated.RequestID == "" || updated.RequestID == "concurrent-edit" {
		t.Fatalf("request ID = %q, err=%v; want a new request", updated.RequestID, err)
	}
	if len(updated.Env) != 1 || updated.Env[0].Name != "RESET_TEST" || updated.Env[0].Value != "preserved" {
		t.Fatalf("concurrent edit was lost: env = %#v", updated.Env)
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

func TestResetBuildCacheWaitsForPodsBeforeDeletingPVC(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const ns = "hive-bcdfghjklmnp-build"
	deployment := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp-buildkitd", Namespace: ns}}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "buildkitd-0", Namespace: ns, Labels: map[string]string{"app": "hive-bcdfghjklmnp-buildkitd"}}}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp-buildkitd-cache", Namespace: ns}}
	kube := fake.NewSimpleClientset(deployment, pod, pvc)
	listed := make(chan struct{})
	kube.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		select {
		case <-listed:
		default:
			close(listed)
		}
		return false, nil, nil
	})
	store := NewStore(kube, newFakeDynamic(), "agenthive")
	spec := StoredSpec{ID: "bcdfghjklmnp", Name: "reset-test", Namespace: "hive-bcdfghjklmnp", Mode: "persistent", AgentType: AgentOpenCode, BuildkitEnabled: true}
	if err := store.Reserve(context.Background(), spec, "req"); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{k8s: kube, store: store}
	finished := make(chan error, 1)
	go func() {
		_, _, err := p.resetBuildCacheResources(ctx, spec)
		finished <- err
	}()
	select {
	case <-listed:
	case <-time.After(time.Second):
		t.Fatal("reset did not check for buildkitd pods")
	}
	cancel()
	if err := <-finished; err == nil {
		t.Fatal("reset continued while buildkitd pod remained")
	}
	if _, err := kube.CoreV1().PersistentVolumeClaims(ns).Get(context.Background(), pvc.Name, metav1.GetOptions{}); err != nil {
		t.Fatalf("cache PVC deleted before the pod stopped: %v", err)
	}
}

func TestResetBuildCachePreservesStopDuringReset(t *testing.T) {
	ctx := context.Background()
	const id, ns = "bcdfghjklmnp", "hive-bcdfghjklmnp"
	kube := fake.NewSimpleClientset(
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: ns + "-buildkitd", Namespace: ns + "-build"}},
		&corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: ns + "-buildkitd-cache", Namespace: ns + "-build"}},
	)
	store := NewStore(kube, newFakeDynamic(), "agenthive")
	spec := StoredSpec{ID: id, Name: "reset-test", Namespace: ns, Mode: "persistent", AgentType: AgentOpenCode, BuildkitEnabled: true}
	if err := store.Reserve(ctx, spec, "old"); err != nil {
		t.Fatal(err)
	}
	kube.PrependReactor("delete", "persistentvolumeclaims", func(action k8stesting.Action) (bool, runtime.Object, error) {
		current, err := store.GetByID(ctx, id)
		if err != nil {
			return true, nil, err
		}
		current.Stopped = true
		if err := store.SaveSpec(ctx, *current, "stop-request"); err != nil {
			return true, nil, err
		}
		return false, nil, nil
	})
	p := &Provisioner{k8s: kube, store: store}
	_, stopped, err := p.resetBuildCacheResources(ctx, spec)
	if err != nil || !stopped {
		t.Fatalf("reset stopped=%v, err=%v; want stopped reset", stopped, err)
	}
	updated, err := store.GetByID(ctx, id)
	if err != nil || !updated.Stopped || updated.RequestID == "stop-request" {
		t.Fatalf("stored stopped state/request = %v/%q, err=%v", updated.Stopped, updated.RequestID, err)
	}
}

func TestBuildCacheResetConditionAppearsInStatus(t *testing.T) {
	spec := StoredSpec{WorkloadPhase: string(PhaseRunning)}
	apiMeta.SetStatusCondition(&spec.Conditions, metav1.Condition{Type: buildCacheResetCondition, Status: metav1.ConditionFalse, Reason: "Resetting", Message: "Resetting the build cache"})
	if phase, message := phaseFor(spec, PhaseRunning, ""); phase != PhaseUpdating || message != "Resetting the build cache" {
		t.Fatalf("reset status = %s %q, want Updating with progress", phase, message)
	}
	apiMeta.SetStatusCondition(&spec.Conditions, metav1.Condition{Type: buildCacheResetCondition, Status: metav1.ConditionFalse, Reason: "Failed", Message: "Build cache reset failed: timed out"})
	if phase, message := phaseFor(spec, PhaseRunning, ""); phase != PhaseRunning || message != "" {
		t.Fatalf("failed reset on running workload = %s %q, want Running", phase, message)
	}
	if phase, message := phaseFor(spec, PhaseDegraded, "workload degraded"); phase != PhaseDegraded || message != "Build cache reset failed: timed out" {
		t.Fatalf("failed reset on degraded workload = %s %q, want Degraded with reset error", phase, message)
	}
}

func TestBuildCacheResetConditionPhases(t *testing.T) {
	const interruptedMessage = "the build cache reset was interrupted; reset the build cache again"
	for _, tc := range []struct {
		name       string
		reason     string
		message    string
		transition time.Time
		workload   Phase
		wantPhase  Phase
		wantMsg    string
	}{
		{"resetting fresh", "Resetting", "Resetting the build cache", time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC), PhaseRunning, PhaseUpdating, "Resetting the build cache"},
		{"resetting stale", "Resetting", "Resetting the build cache", time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), PhaseRunning, PhaseRunning, interruptedMessage},
		{"failed running", "Failed", "Build cache reset failed: timed out", time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), PhaseRunning, PhaseRunning, "workload message"},
		{"failed degraded", "Failed", "Build cache reset failed: timed out", time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), PhaseDegraded, PhaseDegraded, "Build cache reset failed: timed out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := StoredSpec{Conditions: []metav1.Condition{{
				Type: buildCacheResetCondition, Status: metav1.ConditionFalse,
				Reason: tc.reason, Message: tc.message, LastTransitionTime: metav1.NewTime(tc.transition),
			}}}
			if phase, message := phaseFor(spec, tc.workload, "workload message"); phase != tc.wantPhase || message != tc.wantMsg {
				t.Fatalf("phaseFor = %s %q, want %s %q", phase, message, tc.wantPhase, tc.wantMsg)
			}
		})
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
		{"change applying", func(s *StoredSpec) {}, ErrBuildCacheUnavailable},
		{"backup", func(s *StoredSpec) { s.Backup = &BackupState{} }, ErrBuildCacheUnavailable},
		{"restore hold", func(s *StoredSpec) { s.Restored = "pending" }, ErrRestoreHold},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := StoredSpec{ID: "bcdfghjklmnp", Name: "reset-test", Namespace: "hive-bcdfghjklmnp", Mode: "persistent", AgentType: AgentOpenCode, BuildkitEnabled: true, ObservedRequest: "req"}
			tc.edit(&spec)
			kube := fake.NewSimpleClientset()
			store := NewStore(kube, newFakeDynamic(), "agenthive")
			if err := store.Reserve(ctx, spec, "req"); err != nil {
				t.Fatal(err)
			}
			observed := "req"
			if tc.name == "change applying" {
				observed = ""
			}
			if err := store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) { status.ObservedRequest = observed }); err != nil {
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
	spec := StoredSpec{ID: "bcdfghjklmnp", Name: "reset-test", Namespace: "hive-bcdfghjklmnp", Mode: "persistent", AgentType: AgentOpenCode, BuildkitEnabled: true, ObservedRequest: "req"}
	if err := store.Reserve(ctx, spec, "req"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) { status.ObservedRequest = "req" }); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{k8s: kube, store: store}
	p.buildCacheResets.Store(spec.ID, struct{}{})
	if _, err := p.ResetBuildCache(ctx, spec.ID); !errors.Is(err, ErrBuildCacheResetting) {
		t.Fatalf("ResetBuildCache error = %v, want %v", err, ErrBuildCacheResetting)
	}
}
