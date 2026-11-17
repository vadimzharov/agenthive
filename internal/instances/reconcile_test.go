package instances

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

func crObj(gen int64, ann map[string]string, deleting bool, finalizers ...string) *v1alpha1.AgentInstance {
	cr := &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Name: "bcdfghjklmnp", Generation: gen, Annotations: ann, Finalizers: finalizers}}
	if deleting {
		now := metav1.Now()
		cr.DeletionTimestamp = &now
	}
	return cr
}

// Status writes (the controller's own) must not re-trigger it, or a
// failing attempt would retry in a hot loop instead of backing off.
func TestWorkChangedPredicate(t *testing.T) {
	pred := workChanged()
	base := crObj(1, map[string]string{requestAnnotation: "a"}, false, teardownFinalizer)
	statusOnly := base.DeepCopy()
	statusOnly.Status.ReconcileError = "boom"
	cases := []struct {
		name string
		new  *v1alpha1.AgentInstance
		want bool
	}{
		{"status only", statusOnly, false},
		{"spec (generation)", crObj(2, map[string]string{requestAnnotation: "a"}, false, teardownFinalizer), true},
		{"new request", crObj(1, map[string]string{requestAnnotation: "b"}, false, teardownFinalizer), true},
		{"deletion", crObj(1, map[string]string{requestAnnotation: "a"}, true, teardownFinalizer), true},
		{"finalizer removed", crObj(1, map[string]string{requestAnnotation: "a"}, false), true},
	}
	for _, c := range cases {
		if got := pred.Update(event.UpdateEvent{ObjectOld: base, ObjectNew: c.new}); got != c.want {
			t.Errorf("%s: predicate = %v, want %v", c.name, got, c.want)
		}
	}
}

func newReconcileTestProvisioner(t *testing.T) (*Provisioner, *fake.Clientset) {
	t.Helper()
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), storeTestNS)
	settings := NewAgentSettingsStore(client, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	// helm is nil: any test that reaches a Helm call panics, which is how
	// these tests prove a path never runs Helm.
	return &Provisioner{k8s: client, store: store, agentSettings: settings, cfg: DefaultConfig()}, client
}

func createTestCR(t *testing.T, p *Provisioner, spec StoredSpec, gen int64, requestID string) {
	t.Helper()
	cr := specToCR(spec, storeTestNS)
	cr.Generation = gen
	if requestID != "" {
		cr.Annotations = map[string]string{requestAnnotation: requestID}
	}
	u, err := toUnstructured(cr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.store.crs().Create(context.Background(), u, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func reconcileOnce(t *testing.T, p *Provisioner, id string) error {
	t.Helper()
	_, err := (&instanceReconciler{p: p}).Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Namespace: storeTestNS, Name: id}})
	return err
}

// A record migrated from a ConfigMap is adopted as already applied: it
// gets the finalizer and its generation is marked observed, with no Helm
// run (helm is nil here) -- so the upgrade doesn't re-render every
// instance.
func TestReconcileAdoptsMigratedRecord(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	createTestCR(t, p, spec, 3, "")

	for i := 0; i < 2; i++ { // the second pass finds nothing new
		if err := reconcileOnce(t, p, spec.ID); err != nil {
			t.Fatalf("pass %d: %v", i+1, err)
		}
	}
	cr, err := p.store.GetCR(context.Background(), spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Status.ObservedGeneration != 3 {
		t.Fatalf("observedGeneration = %d, want 3", cr.Status.ObservedGeneration)
	}
	if len(cr.Finalizers) != 1 || cr.Finalizers[0] != teardownFinalizer {
		t.Fatalf("finalizers = %v", cr.Finalizers)
	}
}

// A failed attempt is recorded against the request, so the API waiting on
// it returns the error, and the instance shows Failed while its create
// never finished.
func TestReconcileRecordsFailure(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Provisioning: true}
	createTestCR(t, p, spec, 1, "req-1")
	cr, _ := p.store.GetCR(ctx, spec.ID)
	cr.Status.Provisioning = true
	now := metav1.Now()
	cr.Status.CreatedAt = &now
	if _, err := p.store.updateStatus(ctx, cr); err != nil {
		t.Fatal(err)
	}
	// Someone else's namespace has this instance's name: never adopted.
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	if err := reconcileOnce(t, p, spec.ID); !errors.Is(err, ErrNamespaceTaken) {
		t.Fatalf("reconcile err = %v, want ErrNamespaceTaken", err)
	}
	cr, _ = p.store.GetCR(ctx, spec.ID)
	if cr.Status.ObservedRequest != "req-1" || !strings.Contains(cr.Status.ReconcileError, spec.Namespace) || !cr.Status.Provisioning {
		t.Fatalf("status = %+v", cr.Status)
	}
	if _, err := p.store.WaitForRequest(ctx, spec.ID, "req-1"); err == nil || !strings.Contains(err.Error(), spec.Namespace) {
		t.Fatalf("WaitForRequest err = %v, want the reconcile error", err)
	}
	got, _ := p.store.Get(ctx, "dev")
	if phase, _ := computeStatus(ctx, client, *got); phase != PhaseFailed {
		t.Fatalf("phase = %s, want Failed", phase)
	}
	// A failed create can be edited (to fix it); one still running can't.
	if got.ReconcileError == "" {
		t.Fatal("ReconcileError not read back")
	}
}

// A new record whose initial status (written right after the CR, in a
// second call) isn't there yet must not be treated as an existing
// instance: that ran the update path for a create and skipped restoring
// its saved config. helm is nil, so applying anything would panic.
func TestReconcileWaitsForNewRecordStatus(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, RestoredConfigFrom: "cfg"}
	cr := specToCR(spec, storeTestNS)
	cr.Status = v1alpha1.AgentInstanceStatus{}
	cr.Annotations = map[string]string{requestAnnotation: "req-1"}
	cr.CreationTimestamp = metav1.Now()
	u, _ := toUnstructured(cr)
	if _, err := p.store.crs().Create(ctx, u, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	res, err := (&instanceReconciler{p: p}).Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: storeTestNS, Name: spec.ID}})
	if err != nil || res.RequeueAfter == 0 {
		t.Fatalf("Reconcile = %+v, %v; want a requeue and no work", res, err)
	}

	// Never initialized, past the grace period: the controller writes
	// the initial status itself, as a create.
	old := spec
	old.ID, old.Namespace = "qrstvwxz2456", "hive-qrstvwxz2456"
	cr = specToCR(old, storeTestNS)
	cr.Status = v1alpha1.AgentInstanceStatus{}
	cr.Annotations = map[string]string{requestAnnotation: "req-2"}
	cr.CreationTimestamp = metav1.NewTime(time.Now().Add(-time.Hour))
	u, _ = toUnstructured(cr)
	if _, err := p.store.crs().Create(ctx, u, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := reconcileOnce(t, p, old.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := p.store.GetCR(ctx, old.ID)
	if !got.Status.Provisioning || got.Status.CreatedAt == nil {
		t.Fatalf("status = %+v, want an initialized create", got.Status)
	}
}

// fakeController stands in for the controller: it marks every request as
// handled, successfully, until ctx ends.
func fakeController(ctx context.Context, store *Store) {
	for ctx.Err() == nil {
		list, err := store.crs().List(ctx, metav1.ListOptions{})
		if err == nil {
			for i := range list.Items {
				cr, _ := fromUnstructured(&list.Items[i])
				req := cr.Annotations[requestAnnotation]
				if req != "" && cr.Status.ObservedRequest != req {
					_ = store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
						s.ObservedRequest = req
						s.Provisioning = false
					})
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func crJSON(t *testing.T, p *Provisioner, id string) string {
	t.Helper()
	u, err := p.store.crs().Get(context.Background(), id, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(u.Object)
	return string(b)
}

// Create and Update save the spec and wait for the controller; passwords
// go to the pending Secret and never into the AgentInstance.
func TestCreateAndUpdateWaitForController(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go fakeController(ctx, p.store)

	inst, err := p.Create(ctx, CreateRequest{Name: "dev", AgentType: "claude", ServerPassword: "create-s3cret"}, true)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	id := inst.Spec.ID
	if inst.Spec.Provisioning {
		t.Fatal("Create returned before the controller finished")
	}
	sec, err := client.CoreV1().Secrets(storeTestNS).Get(ctx, pendingCredentialsName(id), metav1.GetOptions{})
	if err != nil || string(sec.Data[pwKeyServer]) != "create-s3cret" {
		t.Fatalf("pending credentials = %+v, %v", sec, err)
	}

	if _, err := p.Update(ctx, "dev", UpdateRequest{BrowserPassword: "update-s3cret"}, true); err != nil {
		t.Fatalf("Update: %v", err)
	}
	sec, _ = client.CoreV1().Secrets(storeTestNS).Get(ctx, pendingCredentialsName(id), metav1.GetOptions{})
	if string(sec.Data[pwKeyBrowser]) != "update-s3cret" || string(sec.Data[pwKeyServer]) != "create-s3cret" {
		t.Fatalf("pending credentials after update: %v", sec.Data)
	}
	if j := crJSON(t, p, id); strings.Contains(j, "s3cret") {
		t.Fatalf("a password reached the AgentInstance: %s", j)
	}
}

// Without wait (the API's default, issue #147) a change is accepted and
// returned right away: the instance carries the new requestId, shows
// Provisioning/Updating until the controller reports it, and then the
// observed request catches up.
func TestCreateAndUpdateWithoutWait(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	inst, err := p.Create(ctx, CreateRequest{Name: "dev", AgentType: "claude"}, false)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if inst.Phase != PhaseProvisioning || inst.RequestID == "" || inst.ObservedRequestID != "" {
		t.Fatalf("accepted create = phase %s, request %q, observed %q", inst.Phase, inst.RequestID, inst.ObservedRequestID)
	}

	go fakeController(ctx, p.store) // now the "controller" catches up
	if _, err := p.store.WaitForRequest(ctx, inst.Spec.ID, inst.RequestID); err != nil {
		t.Fatal(err)
	}

	upd, err := p.Update(ctx, "dev", UpdateRequest{BrowserEnabled: boolPtr(true)}, false)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if upd.RequestID == inst.RequestID || upd.RequestID == "" {
		t.Fatalf("update reused or lacks a request ID: %q", upd.RequestID)
	}
	if _, err := p.store.WaitForRequest(ctx, inst.Spec.ID, upd.RequestID); err != nil {
		t.Fatal(err)
	}
	got, err := p.Get(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if got.ObservedRequestID != upd.RequestID || got.Phase == PhaseUpdating {
		t.Fatalf("after apply: observed %q (want %q), phase %s", got.ObservedRequestID, upd.RequestID, got.Phase)
	}
}

// Each request is answered with its own result: a failure recorded for an
// older request doesn't satisfy a newer one.
func TestWaitForRequestMatchesItsOwnRequest(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	createTestCR(t, p, spec, 1, "new")
	_ = p.store.UpdateStatus(ctx, spec.ID, func(s *v1alpha1.AgentInstanceStatus) {
		s.ObservedRequest, s.ReconcileError = "old", "old failure"
	})
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, err := p.store.WaitForRequest(short, spec.ID, "new"); !errors.Is(err, errStillApplying) {
		t.Fatalf("err = %v, want errStillApplying (the old result must not count)", err)
	}
	_ = p.store.UpdateStatus(ctx, spec.ID, func(s *v1alpha1.AgentInstanceStatus) {
		s.ObservedRequest, s.ReconcileError = "new", ""
	})
	if _, err := p.store.WaitForRequest(ctx, spec.ID, "new"); err != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestSweepPendingCredentials(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	live := StoredSpec{Name: "live", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	createTestCR(t, p, live, 1, "")
	old := metav1.NewTime(time.Now().Add(-time.Hour))
	for _, s := range []struct {
		id      string
		created metav1.Time
	}{{"bcdfghjklmnp", old}, {"qrstvwxz2456", old}, {"zzzzzzzzzzzz", metav1.Now()}} {
		sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
			Name: pendingCredentialsName(s.id), Namespace: storeTestNS, CreationTimestamp: s.created,
			Labels: map[string]string{pendingCredentialsLabel: "true", instanceIDLabel: s.id},
		}}
		if _, err := client.CoreV1().Secrets(storeTestNS).Create(ctx, sec, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.store.SweepPendingCredentials(ctx); err != nil {
		t.Fatal(err)
	}
	for id, wantGone := range map[string]bool{"bcdfghjklmnp": false, "qrstvwxz2456": true, "zzzzzzzzzzzz": false} {
		_, err := client.CoreV1().Secrets(storeTestNS).Get(ctx, pendingCredentialsName(id), metav1.GetOptions{})
		if gone := apierrors.IsNotFound(err); gone != wantGone {
			t.Errorf("%s: gone=%v, want %v", id, gone, wantGone)
		}
	}
}
