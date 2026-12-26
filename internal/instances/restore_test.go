package instances

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/apikeys"
	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/backup/restore"
	corev1 "k8s.io/api/core/v1"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const restoredID = "bcdfghjklmnp"

// restoredRecord writes a record as a restore does: on hold, without the
// finalizer, with the status kept from the backup.
func restoredRecord(t *testing.T, p *Provisioner, spec StoredSpec, hold string, updatedAt time.Time) {
	t.Helper()
	cr := specToCR(spec, storeTestNS)
	cr.Annotations = map[string]string{requestAnnotation: "req-backup", backup.HoldAnnotation: hold}
	cr.Finalizers = nil
	u, err := toUnstructured(cr)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := p.store.crs().Create(ctx, u, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	created := metav1.NewTime(updatedAt.Add(-time.Hour))
	updated := metav1.NewTime(updatedAt)
	if err := p.store.UpdateStatus(ctx, spec.ID, func(s *v1alpha1.AgentInstanceStatus) {
		s.CreatedAt, s.UpdatedAt = &created, &updated
	}); err != nil {
		t.Fatal(err)
	}
}

func restoredSpec() StoredSpec {
	return StoredSpec{Name: "dev", ID: restoredID, Namespace: "hive-" + restoredID, AgentType: AgentClaude,
		Owner: "local:alice", Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{}`)}}
}

func agentNamespace(id string, labels map[string]string) *corev1.Namespace {
	if labels == nil {
		labels = map[string]string{instanceIDLabel: id}
	}
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-" + id, Labels: labels}}
}

func reconcileRestored(t *testing.T, p *Provisioner) reconcile.Result {
	t.Helper()
	res, err := (&instanceReconciler{p: p}).Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Namespace: storeTestNS, Name: restoredID}})
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	return res
}

func TestReconcileConnectsRestoredAgent(t *testing.T) {
	ctx := context.Background()
	p, client := newReconcileTestProvisioner(t)
	keys := apikeys.NewStore(client, storeTestNS)
	p.SetInstanceKeyStore(keys)
	value, keyID := apikeys.GenerateKey()
	updatedAt := time.Now().Add(-24 * time.Hour)
	for _, obj := range []*corev1.Secret{
		{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-access", Namespace: "hive-" + restoredID}, Data: map[string][]byte{"api-key": []byte(value)}},
		// The agent was edited after the backup.
		{ObjectMeta: metav1.ObjectMeta{Name: "sh.helm.release.v1.dev.v3", Namespace: "hive-" + restoredID, Labels: map[string]string{"owner": "helm", "status": "deployed"}, CreationTimestamp: metav1.Now()}, Type: "helm.sh/release.v1"},
	} {
		if _, err := client.CoreV1().Secrets(obj.Namespace).Create(ctx, obj, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := client.CoreV1().Namespaces().Create(ctx, agentNamespace(restoredID, nil), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	spec := restoredSpec()
	spec.Capabilities["terminal"] = json.RawMessage(`{"tty":{"external":true,"auth":"agenthive"}}`)
	spec.Capabilities["web-share"] = json.RawMessage(`{"share":{"external":true,"host":"share.example","auth":"agenthive"}}`)
	restoredRecord(t, p, spec, backup.HoldPending, updatedAt)

	reconcileRestored(t, p) // helm is nil: rendering anything would panic

	cr, err := p.store.GetCR(ctx, restoredID)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(cr.Spec.Capabilities["terminal"].Raw); !strings.Contains(got, `"auth":"agenthive"`) {
		t.Fatalf("restored AgentHive sign-in mode was lost: %s", got)
	}
	if got := string(cr.Spec.Capabilities["web-share"].Raw); !strings.Contains(got, `"auth":"agenthive"`) {
		t.Fatalf("restored extension sign-in mode was lost: %s", got)
	}
	if _, held := cr.Annotations[backup.HoldAnnotation]; held {
		t.Error("the hold is still there")
	}
	if len(cr.Finalizers) != 1 || cr.Finalizers[0] != teardownFinalizer {
		t.Errorf("finalizers = %v", cr.Finalizers)
	}
	st := cr.Status
	if st.ObservedRequest != "req-backup" || st.ObservedGeneration != cr.Generation || st.Provisioning || st.UpdatedAt == nil || st.UpdatedAt.Unix() != updatedAt.Unix() {
		t.Errorf("status = %+v", st)
	}
	if c := apiMeta.FindStatusCondition(st.Conditions, settingsOutdatedCondition); c == nil || c.Status != metav1.ConditionTrue {
		t.Errorf("no %s condition: %+v", settingsOutdatedCondition, st.Conditions)
	}
	// The agent keeps its key: only its digest is registered.
	stored, err := client.CoreV1().Secrets(storeTestNS).Get(ctx, apikeys.SecretName(keyID), metav1.GetOptions{})
	if err != nil || string(stored.Data["digest"]) != string(apikeys.HashSecret(value)) || stored.Labels[apikeys.LabelKeyInstance] != restoredID {
		t.Errorf("registered key = %+v, %v", stored, err)
	}
	if strings.Contains(string(stored.Data["digest"]), value) {
		t.Error("the key's value is stored")
	}
	pod, _ := client.CoreV1().Secrets("hive-"+restoredID).Get(ctx, "agenthive-access", metav1.GetOptions{})
	if string(pod.Data["api-key"]) != value {
		t.Error("the agent's key was changed")
	}
	if phase, _ := phaseFor(crToSpec(cr), PhaseRunning, ""); phase != PhaseRunning {
		t.Errorf("phase after connecting = %s", phase)
	}
}

func TestReconcileRestoredWithoutNamespace(t *testing.T) {
	ctx := context.Background()
	p, _ := newReconcileTestProvisioner(t)
	restoredRecord(t, p, restoredSpec(), backup.HoldPending, time.Now())
	reconcileRestored(t, p)
	reconcileRestored(t, p) // and it stays so
	cr, _ := p.store.GetCR(ctx, restoredID)
	if cr.Annotations[backup.HoldAnnotation] != backup.HoldNotDeployed || len(cr.Finalizers) != 0 {
		t.Fatalf("annotations %v finalizers %v", cr.Annotations, cr.Finalizers)
	}
	spec := crToSpec(cr)
	if phase, msg := computeStatus(ctx, nil, spec); phase != PhaseNotDeployed || msg != notDeployedMessage {
		t.Errorf("phase = %s %q", phase, msg)
	}
	if computeAgentReady(ctx, fake.NewSimpleClientset(), spec) {
		t.Error("a not deployed agent is ready")
	}
}

func TestReconcileRestoredNamespaceConflictAndTerminating(t *testing.T) {
	ctx := context.Background()
	p, client := newReconcileTestProvisioner(t)
	if _, err := client.CoreV1().Namespaces().Create(ctx, agentNamespace(restoredID, map[string]string{instanceIDLabel: "someoneelse"}), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	restoredRecord(t, p, restoredSpec(), backup.HoldPending, time.Now())
	if res := reconcileRestored(t, p); res.RequeueAfter == 0 {
		t.Error("no requeue for a conflict")
	}
	cr, _ := p.store.GetCR(ctx, restoredID)
	if cr.Annotations[backup.HoldAnnotation] != backup.HoldPending || len(cr.Finalizers) != 0 {
		t.Fatalf("annotations %v finalizers %v", cr.Annotations, cr.Finalizers)
	}
	if phase, msg := computeStatus(ctx, nil, crToSpec(cr)); phase != PhaseRestoring || !strings.Contains(msg, "belongs to another agent") {
		t.Errorf("phase = %s %q", phase, msg)
	}

	ns, _ := client.CoreV1().Namespaces().Get(ctx, "hive-"+restoredID, metav1.GetOptions{})
	ns.Labels[instanceIDLabel] = restoredID
	now := metav1.Now()
	ns.DeletionTimestamp = &now
	_, _ = client.CoreV1().Namespaces().Update(ctx, ns, metav1.UpdateOptions{})
	if res := reconcileRestored(t, p); res.RequeueAfter == 0 {
		t.Error("no requeue while the namespace terminates")
	}
	cr, _ = p.store.GetCR(ctx, restoredID)
	if cr.Annotations[backup.HoldAnnotation] != backup.HoldPending {
		t.Errorf("annotations %v", cr.Annotations)
	}
}

func TestRestoredAgentActions(t *testing.T) {
	ctx := context.Background()
	p, client := newReconcileTestProvisioner(t)
	if _, err := client.CoreV1().Namespaces().Create(ctx, agentNamespace(restoredID, nil), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	podKey := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-access", Namespace: "hive-" + restoredID}, Data: map[string][]byte{"api-key": []byte("x")}}
	_, _ = client.CoreV1().Secrets(podKey.Namespace).Create(ctx, podKey, metav1.CreateOptions{})
	p.SetInstanceKeyStore(apikeys.NewStore(client, storeTestNS))
	restoredRecord(t, p, restoredSpec(), backup.HoldPending, time.Now())

	for name, call := range map[string]func() error{
		"stop":            func() error { _, err := p.Stop(ctx, restoredID); return err },
		"start":           func() error { _, err := p.Start(ctx, restoredID); return err },
		"restart":         func() error { _, err := p.Restart(ctx, restoredID); return err },
		"update":          func() error { _, err := p.Update(ctx, restoredID, UpdateRequest{}, false); return err },
		"update-instance": func() error { _, err := p.UpdateInstance(ctx, restoredID, false); return err },
	} {
		if err := call(); !errors.Is(err, ErrRestoreHold) {
			t.Errorf("%s on hold: %v", name, err)
		}
	}
	spec, _ := p.store.GetByID(ctx, restoredID)
	if err := p.checkBackupAllowed(ctx, *spec); !errors.Is(err, ErrBackupConflict) {
		t.Errorf("backup on hold: %v", err)
	}
	// Delete removes the record only: the agent's namespace and key stay.
	if _, err := p.Delete(ctx, *spec, true); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := p.store.GetCR(ctx, restoredID); !errors.Is(err, ErrNotFound) {
		t.Errorf("record after delete: %v", err)
	}
	if _, err := client.CoreV1().Namespaces().Get(ctx, "hive-"+restoredID, metav1.GetOptions{}); err != nil {
		t.Errorf("namespace after delete: %v", err)
	}
	if _, err := client.CoreV1().Secrets("hive-"+restoredID).Get(ctx, "agenthive-access", metav1.GetOptions{}); err != nil {
		t.Errorf("the agent's key after delete: %v", err)
	}
}

func TestNotDeployedAgentStartRunsTheCreate(t *testing.T) {
	ctx := context.Background()
	p, _ := newReconcileTestProvisioner(t)
	spec := restoredSpec()
	spec.Stopped = true
	restoredRecord(t, p, spec, backup.HoldNotDeployed, time.Now())

	for name, call := range map[string]func() error{
		"stop":            func() error { _, err := p.Stop(ctx, restoredID); return err },
		"restart":         func() error { _, err := p.Restart(ctx, restoredID); return err },
		"update-instance": func() error { _, err := p.UpdateInstance(ctx, restoredID, false); return err },
	} {
		if err := call(); !errors.Is(err, ErrNotDeployed) {
			t.Errorf("%s while not deployed: %v", name, err)
		}
	}

	// The controller's watch only wakes up for a new request: the write
	// that removes the hold must bring one, or nothing creates the agent
	// (seen on k8s-03).
	var holdReleased []string
	p.store.dyn.(*dynamicfake.FakeDynamicClient).PrependReactor("patch", "agentinstances", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if body := string(a.(k8stesting.PatchAction).GetPatch()); strings.Contains(body, `"`+backup.HoldAnnotation+`":null`) {
			holdReleased = append(holdReleased, body)
		}
		return false, nil, nil
	})
	if _, err := p.Start(ctx, restoredID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if len(holdReleased) != 1 || !strings.Contains(holdReleased[0], requestAnnotation) {
		t.Errorf("hold released by %v", holdReleased)
	}
	cr, _ := p.store.GetCR(ctx, restoredID)
	if _, held := cr.Annotations[backup.HoldAnnotation]; held {
		t.Error("the hold is still there")
	}
	if !cr.Status.Provisioning || cr.Status.CreatedAt == nil || cr.Spec.Stopped || cr.Annotations[requestAnnotation] == "req-backup" || cr.Status.ObservedRequest != "" {
		t.Errorf("after Start: spec.stopped=%v status=%+v request=%s", cr.Spec.Stopped, cr.Status, cr.Annotations[requestAnnotation])
	}
	if _, err := p.Start(ctx, restoredID); err == nil {
		t.Error("a second Start was accepted")
	}
}

func TestRestoredChangeRefusedWhileCredentialNeedsValue(t *testing.T) {
	ctx := context.Background()
	p, _ := newReconcileTestProvisioner(t)
	p.creds = listMetadataReaderStub{metadata: []CredentialMetadata{{ID: "c1", Name: "gh-token", NeedsValue: true}, {ID: "c2", Name: "llm", NeedsValue: false}}}
	spec := restoredSpec()
	spec.EnvCredentialIDs = []string{"c1", "c2"}
	err := p.checkRestoredChange(ctx, spec)
	var needs *CredentialNeedsValueError
	if !errors.As(err, &needs) || len(needs.Names) != 1 || needs.Names[0] != "gh-token" {
		t.Fatalf("err = %v", err)
	}
	spec.EnvCredentialIDs = []string{"c2"}
	if err := p.checkRestoredChange(ctx, spec); err != nil {
		t.Errorf("credentials with values: %v", err)
	}

	// A stopped agent with such a credential can't be started.
	spec.EnvCredentialIDs = []string{"c1"}
	spec.Stopped = true
	if err := p.store.Reserve(ctx, spec, "req-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Start(ctx, spec.ID); !errors.As(err, &needs) {
		t.Errorf("Start: %v", err)
	}
}

func TestSkipRestoredAndPhases(t *testing.T) {
	specs := []StoredSpec{{ID: "a"}, {ID: "b", Restored: backup.HoldPending}, {ID: "c", Restored: backup.HoldNotDeployed}}
	if got := skipRestored(specs); len(got) != 1 || got[0].ID != "a" {
		t.Errorf("skipRestored = %v", got)
	}
	if len(specs) != 3 {
		t.Error("skipRestored changed its input")
	}
	if phase, _ := phaseFor(StoredSpec{Restored: backup.HoldPending}, "", ""); phase != PhaseRestoring {
		t.Errorf("pending phase = %s", phase)
	}
	if phase, _ := phaseFor(StoredSpec{Restored: backup.HoldNotDeployed, Deleting: true}, "", ""); phase != PhaseDeleting {
		t.Errorf("deleting phase = %s", phase)
	}
}

// Records on hold are connected only after the restart, and the restore
// ends once none is left to connect.
func TestRestoredAgentsConnectOnlyAfterTheRestart(t *testing.T) {
	ctx := context.Background()
	p, client := newReconcileTestProvisioner(t)
	state := func(phase string) {
		t.Helper()
		cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: restore.StateConfigMap, Namespace: storeTestNS}, Data: map[string]string{"state.json": `{"phase":"` + phase + `","checksum":"x"}`}}
		_ = client.CoreV1().ConfigMaps(storeTestNS).Delete(ctx, cm.Name, metav1.DeleteOptions{})
		if _, err := client.CoreV1().ConfigMaps(storeTestNS).Create(ctx, cm, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	state("restart")
	restoredRecord(t, p, restoredSpec(), backup.HoldPending, time.Now())
	if res := reconcileRestored(t, p); res.RequeueAfter == 0 {
		t.Error("no requeue while the restore waits for the restart")
	}
	if cr, _ := p.store.GetCR(ctx, restoredID); cr.Annotations[backup.HoldAnnotation] != backup.HoldPending {
		t.Fatalf("placed before the restart: %v", cr.Annotations)
	}
	if moved, err := restore.MarkRestarted(ctx, client, storeTestNS, time.Now()); err != nil || !moved {
		t.Fatalf("MarkRestarted: %v %v", moved, err)
	}
	reconcileRestored(t, p) // no namespace: not deployed, and nothing left
	if cr, _ := p.store.GetCR(ctx, restoredID); cr.Annotations[backup.HoldAnnotation] != backup.HoldNotDeployed {
		t.Fatalf("after the restart: %v", cr.Annotations)
	}
	s, err := restore.ReadState(ctx, client, storeTestNS)
	if err != nil || s.Phase != restore.PhaseDone {
		t.Fatalf("state = %+v, %v", s, err)
	}
}
