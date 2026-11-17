package instances

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

const storeTestNS = "agenthive"

func newCRTestStore(objects ...*corev1.ConfigMap) (*Store, *fake.Clientset) {
	client := fake.NewSimpleClientset()
	for _, o := range objects {
		if _, err := client.CoreV1().ConfigMaps(storeTestNS).Create(context.Background(), o, metav1.CreateOptions{}); err != nil {
			panic(err)
		}
	}
	return NewStore(client, newFakeDynamic(), storeTestNS), client
}

// fullSpec sets every StoredSpec field the CR carries, so the round trip
// test notices a field that specToCR or crToSpec forgets.
func fullSpec() StoredSpec {
	created := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	updated := created.Add(time.Hour)
	done := updated.Add(time.Minute)
	return StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		Provisioning: true, AgentType: AgentClaude, WorkloadName: "claude-dev",
		RuntimeClassName: "kata", ImageRepository: "repo/img", ImageTag: "v1",
		ToolsImageRepository: "repo/tools", ToolsImageTag: "v2", ToolsDeliveryMode: "image-volume",
		ToolboxDisabled:   true,
		StorageConfigSize: "1Gi", StorageDataSize: "2Gi", StorageWorkspaceSize: "3Gi", StorageClassName: "fast",
		OpencodeConfigJSON: `{"a":1}`, LLMBaseURL: "http://llm", LLMModels: []string{"m1", "m2"}, LLMSetDefault: true,
		IngressHost:       "ui.example.com",
		CodeServerEnabled: true, CodeServerHost: "code.example.com",
		BrowserEnabled: true, BrowserHost: "browser.example.com",
		OpencodeTerminalEnabled: true, OpencodeTerminalHost: "tty.example.com",
		BuildkitEnabled: true, RegistryEnabled: true,
		K8sSandboxEnabled: true, K8sSandboxNamespace: "hive-bcdfghjklmnp-sandbox", K8sAwarenessEnabled: true,
		Repos:           []RepoSpec{{URL: "https://example.com/a.git", Ref: "main"}, {URL: "https://example.com/b.git"}},
		CloneIntoSubdir: true, RestoredConfigFrom: "saved-1",
		ResourceRequestsCPU: "100m", ResourceRequestsMemory: "256Mi", ResourceLimitsMemory: "1Gi",
		SSHCredentialName: "ssh", EnvCredentialNames: []string{"env1"}, DockerConfigCredentialNames: []string{"dc1"},
		CustomSkills: []string{"s1"}, AppliedCustomSkills: map[string]string{"s1": "hash"},
		CreatedAt: created, UpdatedAt: updated,
		Mode: "task", TaskInstructions: "do it", TaskStatus: "Succeeded", TaskCompletedAt: &done,
	}
}

// Every StoredSpec field must survive spec -> CR -> spec, except
// TaskOutput (kept in its own ConfigMap) and the legacy repo fields (folded
// into Repos).
func TestCRConversionRoundTrip(t *testing.T) {
	want := fullSpec()
	got := crToSpec(specToCR(want, storeTestNS))
	if !reflect.DeepEqual(got, want) {
		gj, _ := json.MarshalIndent(got, "", " ")
		wj, _ := json.MarshalIndent(want, "", " ")
		t.Fatalf("round trip differs:\ngot  %s\nwant %s", gj, wj)
	}

	// Guard against a new StoredSpec field nobody mapped: fullSpec must set
	// every field except the ones deliberately not carried by the CR.
	v := reflect.ValueOf(want)
	for i := 0; i < v.NumField(); i++ {
		f := v.Type().Field(i).Name
		switch f {
		case "TaskOutput", "RepoURL", "RepoRef", "ReconcileError", "Deleting", "RequestID", "ObservedRequest", "ReplacedStuckPods",
			"WorkloadPhase", "WorkloadMessage", "Steps", "StepsRequest", "Conditions":
			continue
		}
		if v.Field(i).IsZero() {
			t.Errorf("fullSpec leaves %s unset -- set it and map it in specToCR/crToSpec", f)
		}
	}
}

func TestCRConversionFoldsLegacyRepo(t *testing.T) {
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", RepoURL: "https://example.com/a.git", RepoRef: "dev"}
	got := crToSpec(specToCR(spec, storeTestNS))
	want := []RepoSpec{{URL: "https://example.com/a.git", Ref: "dev"}}
	if !reflect.DeepEqual(got.Repos, want) || got.RepoURL != "" {
		t.Fatalf("Repos = %+v, RepoURL = %q; want %+v and no legacy field", got.Repos, got.RepoURL, want)
	}
}

func TestStoreClaimLifecycle(t *testing.T) {
	store, client := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Provisioning: true}
	if err := store.Reserve(ctx, spec, "r1"); err != nil {
		t.Fatal(err)
	}

	claim, err := client.CoreV1().ConfigMaps(storeTestNS).Get(ctx, nameClaimName("dev"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if claim.Data[nameClaimIDKey] != spec.ID {
		t.Fatalf("claim id = %q", claim.Data[nameClaimIDKey])
	}
	if len(claim.OwnerReferences) != 1 || claim.OwnerReferences[0].Kind != "AgentInstance" || claim.OwnerReferences[0].Name != spec.ID {
		t.Fatalf("claim owners = %+v, want the AgentInstance", claim.OwnerReferences)
	}
	got, err := store.Get(ctx, "dev")
	if err != nil || !got.Provisioning || got.ID != spec.ID {
		t.Fatalf("Get = %+v, %v", got, err)
	}

	if err := deleteRecord(ctx, store, "dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, "dev"); !apierrors.IsNotFound(err) {
		t.Fatalf("Get after Delete: %v", err)
	}
	if _, err := client.CoreV1().ConfigMaps(storeTestNS).Get(ctx, nameClaimName("dev"), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("claim after Delete: %v", err)
	}
	// The name is free again, for a new ID.
	again := spec
	again.ID = "qrstvwxz2456"
	again.Namespace = instanceNamespace(again.ID)
	if err := store.Reserve(ctx, again, "r1"); err != nil {
		t.Fatalf("Reserve after Delete: %v", err)
	}
}

// deleteRecord does what the controller's finalizer does once the
// instance is torn down (the fake client ignores finalizers).
func deleteRecord(ctx context.Context, store *Store, name string) error {
	spec, err := store.Get(ctx, name)
	if err != nil {
		return err
	}
	cr, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		return err
	}
	if err := store.FinalizeRecord(ctx, cr); err != nil {
		return err
	}
	return store.crs().Delete(ctx, cr.Name, metav1.DeleteOptions{})
}

func claimCM(name, id string, created time.Time) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: nameClaimName(name), Namespace: storeTestNS, CreationTimestamp: metav1.NewTime(created)},
		Data:       map[string]string{nameClaimIDKey: id},
	}
}

func TestStoreStaleClaim(t *testing.T) {
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}

	// A claim from a create that died before its CR existed, long enough
	// ago: replaced.
	store, _ := newCRTestStore(claimCM("dev", "zzzzzzzzzzzz", time.Now().Add(-time.Hour)))
	if err := store.Reserve(ctx, spec, "r1"); err != nil {
		t.Fatalf("Reserve over a stale claim: %v", err)
	}
	if got, err := store.Get(ctx, "dev"); err != nil || got.ID != spec.ID {
		t.Fatalf("Get = %+v, %v", got, err)
	}

	// A fresh claim without a CR: that create may still be running.
	store, _ = newCRTestStore(claimCM("dev", "zzzzzzzzzzzz", time.Now()))
	if err := store.Reserve(ctx, spec, "r1"); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("Reserve over a fresh claim: want ErrAlreadyExists, got %v", err)
	}

	// An old claim whose CR exists: a real instance.
	store, _ = newCRTestStore()
	owner := spec
	owner.ID, owner.Namespace = "zzzzzzzzzzzz", "hive-zzzzzzzzzzzz"
	if _, err := store.createCR(ctx, owner, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.client.CoreV1().ConfigMaps(storeTestNS).Create(ctx, claimCM("dev", owner.ID, time.Now().Add(-time.Hour)), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := store.Reserve(ctx, spec, "r1"); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("Reserve over a live instance's claim: want ErrAlreadyExists, got %v", err)
	}
}

func TestStoreTaskOutputOutsideCR(t *testing.T) {
	store, client := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "job", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "task", TaskStatus: "Running"}
	if err := store.Reserve(ctx, spec, "r1"); err != nil {
		t.Fatal(err)
	}
	spec.TaskStatus, spec.TaskOutput = "Succeeded", "all done"
	if err := store.SaveTaskResult(ctx, spec); err != nil {
		t.Fatal(err)
	}

	cm, err := client.CoreV1().ConfigMaps(storeTestNS).Get(ctx, taskOutputName(spec.ID), metav1.GetOptions{})
	if err != nil || cm.Data[taskOutputKey] != "all done" || len(cm.OwnerReferences) != 1 {
		t.Fatalf("task output ConfigMap = %+v, %v", cm, err)
	}
	u, err := store.crs().Get(ctx, spec.ID, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(u.Object); strings.Contains(string(raw), "all done") {
		t.Fatal("task output was written into the AgentInstance")
	}
	if got, err := store.Get(ctx, "job"); err != nil || got.TaskOutput != "all done" || got.TaskStatus != "Succeeded" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	specs, err := store.List(ctx)
	if err != nil || len(specs) != 1 || specs[0].TaskOutput != "all done" {
		t.Fatalf("List = %+v, %v", specs, err)
	}
	if err := deleteRecord(ctx, store, "job"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().ConfigMaps(storeTestNS).Get(ctx, taskOutputName(spec.ID), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("task output after Delete: %v", err)
	}
}

// SaveSpec writes spec and the request annotation, and leaves status --
// the controller's (#140) -- alone.
func TestStoreSaveKeepsControllerStatus(t *testing.T) {
	store, _ := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	if err := store.Reserve(ctx, spec, "r1"); err != nil {
		t.Fatal(err)
	}
	u, err := store.crs().Get(ctx, spec.ID, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cr, _ := fromUnstructured(u)
	cr.Status.Phase = "Running"
	cr.Status.ObservedGeneration = 7
	cr.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Up", LastTransitionTime: metav1.Now()}}
	if _, err := store.updateStatus(ctx, cr); err != nil {
		t.Fatal(err)
	}

	spec.BrowserEnabled = true
	if err := store.SaveSpec(ctx, spec, "r2"); err != nil {
		t.Fatal(err)
	}
	u, _ = store.crs().Get(ctx, spec.ID, metav1.GetOptions{})
	after, _ := fromUnstructured(u)
	if after.Status.Phase != "Running" || after.Status.ObservedGeneration != 7 || len(after.Status.Conditions) != 1 {
		t.Fatalf("controller status lost: %+v", after.Status)
	}
	if after.Annotations[requestAnnotation] != "r2" {
		t.Fatalf("request annotation = %q, want r2", after.Annotations[requestAnnotation])
	}
	if !after.Spec.BrowserEnabled {
		t.Fatal("spec change not saved")
	}
}

func recordCM(spec StoredSpec, labels map[string]string) *corev1.ConfigMap {
	raw, _ := json.Marshal(spec)
	l := map[string]string{managedByLabel: managedByValue, instanceNameLabel: spec.Name}
	for k, v := range labels {
		l[k] = v
	}
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: configMapName(spec.Name), Namespace: storeTestNS, Labels: l},
		Data:       map[string]string{storeConfigMapKind: string(raw)},
	}
}

func TestMigrateConfigMapRecords(t *testing.T) {
	ctx := context.Background()
	current := fullSpec()
	current.TaskOutput = "captured"
	legacyRepo := StoredSpec{Name: "old-repo", ID: "qrstvwxz2456", Namespace: "hive-qrstvwxz2456", AgentType: AgentOpenCode,
		RepoURL: "https://example.com/r.git", RepoRef: "v1", CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	preV03 := StoredSpec{Name: "ancient", AgentType: AgentOpenCode} // no ID/namespace
	notARecord := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "credential-x", Namespace: storeTestNS, Labels: map[string]string{managedByLabel: managedByValue}}}

	store, client := newCRTestStore(recordCM(current, nil), recordCM(legacyRepo, nil), recordCM(preV03, nil), notARecord)

	for run := 1; run <= 2; run++ { // the second run must be a no-op
		if err := store.MigrateConfigMapRecords(ctx); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
	}

	got, err := store.Get(ctx, current.Name)
	if err != nil {
		t.Fatal(err)
	}
	// Compared as JSON: times come back through the API in another
	// location, which reflect.DeepEqual counts as different.
	if gj, wj := mustJSON(t, got), mustJSON(t, current); gj != wj {
		t.Fatalf("migrated record differs:\ngot  %s\nwant %s", gj, wj)
	}
	got, err = store.Get(ctx, legacyRepo.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Repos) != 1 || got.Repos[0].URL != legacyRepo.RepoURL || got.Repos[0].Ref != "v1" || !got.CreatedAt.Equal(legacyRepo.CreatedAt) {
		t.Fatalf("legacy-repo record migrated as %+v", got)
	}

	specs, err := store.List(ctx)
	if err != nil || len(specs) != 2 {
		t.Fatalf("List = %d records, %v; want the 2 migrated ones", len(specs), err)
	}
	for _, name := range []string{current.Name, legacyRepo.Name} {
		cm, _ := client.CoreV1().ConfigMaps(storeTestNS).Get(ctx, configMapName(name), metav1.GetOptions{})
		if cm.Labels[migratedLabel] != "true" {
			t.Errorf("%s not labelled migrated", cm.Name)
		}
		claim, err := client.CoreV1().ConfigMaps(storeTestNS).Get(ctx, nameClaimName(name), metav1.GetOptions{})
		if err != nil || len(claim.OwnerReferences) != 1 {
			t.Errorf("claim for %s: %+v, %v", name, claim, err)
		}
	}
	// The pre-v0.3.0 record stays a ConfigMap, unmigrated, name reserved.
	cm, _ := client.CoreV1().ConfigMaps(storeTestNS).Get(ctx, configMapName(preV03.Name), metav1.GetOptions{})
	if cm.Labels[migratedLabel] != "" {
		t.Error("pre-v0.3.0 record was labelled migrated")
	}
	if _, err := store.Get(ctx, preV03.Name); !errors.Is(err, ErrLegacyInstance) {
		t.Fatalf("Get pre-v0.3.0: want ErrLegacyInstance, got %v", err)
	}
	list, _ := store.crs().List(ctx, metav1.ListOptions{})
	if len(list.Items) != 2 {
		t.Fatalf("%d AgentInstances after two runs; want 2", len(list.Items))
	}

	// Deleting a migrated instance also removes its old ConfigMap, so a
	// downgrade can't bring it back.
	if err := deleteRecord(ctx, store, current.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().ConfigMaps(storeTestNS).Get(ctx, configMapName(current.Name), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("migrated ConfigMap after Delete: %v", err)
	}
}

// A record whose name is claimed by another ID can't be migrated: it's
// reported, left unlabelled, and doesn't stop the others.
func TestMigrateConfigMapRecordsConflict(t *testing.T) {
	ctx := context.Background()
	a := StoredSpec{Name: "a", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	b := StoredSpec{Name: "b", ID: "qrstvwxz2456", Namespace: "hive-qrstvwxz2456", AgentType: AgentClaude}
	store, client := newCRTestStore(recordCM(a, nil), recordCM(b, nil), claimCM("a", "zzzzzzzzzzzz", time.Now()))

	if err := store.MigrateConfigMapRecords(ctx); !IsMigrationIncomplete(err) {
		t.Fatalf("want errMigrationIncomplete, got %v", err)
	}
	cm, _ := client.CoreV1().ConfigMaps(storeTestNS).Get(ctx, configMapName("a"), metav1.GetOptions{})
	if cm.Labels[migratedLabel] != "" {
		t.Error("conflicting record was labelled migrated")
	}
	if _, err := store.Get(ctx, "b"); err != nil {
		t.Fatalf("the other record wasn't migrated: %v", err)
	}
	if _, err := store.crs().Get(ctx, a.ID, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("AgentInstance created for the conflicting record: %v", err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
