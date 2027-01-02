package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/apikeys"
	"github.com/vadimzharov/agenthive/internal/credentials"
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
	initStarted := updated.Add(-time.Minute)
	restartExitCode := 137
	egressProxy := true
	spec := StoredSpec{
		EgressProxyApplied: true,
		EgressPresets:      []string{"internet-only"},
		EgressProxy:        &egressProxy,
		NoProxy:            []string{"internal.example"},
		Tags:               []string{"experimental", "team:payments"},
		ParentID:           "bdfghjklmnpq",
		WebhookID:          "wh-example",
		TaskTimeoutSeconds: 600,
		WebhookDeleteAfter: "24h",
		Template:           "review-template",
		VolumeClaimNames:   map[string]string{"config": "cfg", "data": "dat", "workspace": "wsp"},
		DeletionProtection: true,
		Name:               "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		Provisioning: true, StatusPhase: "Running", AgentType: AgentClaude, WorkloadName: "claude-dev",
		RuntimeClassName: "kata", ReadOnlyRootFilesystem: true,
		Labels:       map[string]string{"team": "payments", "cost-center": "1234"},
		NodeSelector: map[string]string{"workload": "agents"}, Tolerations: []Toleration{{Key: "workload", Operator: "Equal", Value: "agents", Effect: "NoSchedule"}},
		ImageRepository: "repo/img", ImageTag: "v1",
		ToolsImageRepository: "repo/tools", ToolsImageTag: "v2", ToolsDeliveryMode: "image-volume",
		FollowedToolboxImageID: "toolbox-id", FollowedToolboxImageName: "Developer",
		ToolboxDisabled:   true,
		StorageConfigSize: "1Gi", StorageDataSize: "2Gi", StorageWorkspaceSize: "3Gi", StorageHomeSize: "20Gi", KeepHomeFolders: []string{".config", ".foo/bar"}, WorkspaceVolume: "ephemeral", StorageClassName: "fast",
		VolumeRetentionPolicy: "retain",
		OpencodeConfigJSON:    `{"a":1}`, LLMBaseURL: "http://llm", LLMModels: []string{"m1", "m2"}, LLMSetDefault: true,
		IngressHost:       "ui.example.com",
		IngressAuth:       "agenthive",
		CodeServerEnabled: true, CodeServerHost: "code.example.com",
		BrowserEnabled: true, BrowserHost: "browser.example.com",
		BrowserHeadlessEnabled: true,
		BuildkitEnabled:        true, RegistryEnabled: true,
		K8sSandboxEnabled: true, K8sSandboxNamespace: "hive-bcdfghjklmnp-sandbox", K8sAwarenessEnabled: true,
		Repos:           []RepoSpec{{URL: "https://example.com/a.git", Ref: "main"}, {URL: "https://example.com/b.git"}},
		CloneIntoSubdir: true, RestoredConfigFrom: "saved-1", RestoredConfigFromID: "bcdfghjklmnp",
		ResourceRequestsCPU: "100m", ResourceRequestsMemory: "256Mi", ResourceLimitsMemory: "1Gi",
		Env:               []EnvVar{{Name: "USER_FLAG", Value: "enabled"}},
		SSHCredentialName: "ssh", SSHCredentialID: "qrstvwxz2456", EnvCredentialNames: []string{"env1"}, EnvCredentialIDs: []string{"bcdfghjklmnp"}, FileCredentialNames: []string{"file1"}, FileCredentialIDs: []string{"fghjklmnp123"}, DockerConfigCredentialNames: []string{"dc1"}, DockerConfigCredentialIDs: []string{"qrstvwxz2456"},
		CustomSkills: []string{"s1"}, AppliedCustomSkills: map[string]string{"s1": "hash"},
		CreatedAt: created, UpdatedAt: updated,
		Mode: "task", TaskInstructions: "do it", TaskRun: 1, TaskStatus: "Succeeded", TaskStartedAt: &done, TaskCompletedAt: &done,
		LastRestart: &LastRestart{Reason: RestartReasonOOMKilled, Message: "out of memory", ExitCode: &restartExitCode, At: updated},
		TaskPod:     &TaskPodStatus{CreatedAt: updated, InitContainersDone: 2, InitContainersTotal: 4, CurrentInitContainer: "agent-tools-copy", CurrentInitStartedAt: &initStarted},
		TaskHandoff: &TaskHandoffRequest{Request: "include test results"}, TaskHandoffSummary: &TaskModeHandoffSummary{Run: 1, State: TaskHandoffSubmitted, Outcome: TaskHandoffCompleted},
		TaskRecords: []TaskRecord{{ID: "task-123", Status: "Failed", CreatedAt: &created, CompletedAt: &done, RequestedBy: "local:testuser", Preview: "do a thing", Workdir: "/workspace/tasks/task-123", TimeoutSeconds: 3600, PodUID: "pod-uid", Reason: "example failure"}},
		Owner:       "local:testuser",
	}
	// Capabilities map is built from flat fields by normalizeCapabilities.
	spec.Capabilities = buildCapabilitiesMap(&spec)
	spec.CapabilitiesStatus = map[string]v1alpha1.InstanceCapabilityStatus{
		"k8s-sandbox": {Phase: "Ready", Namespace: "hive-bcdfghjklmnp-sandbox"},
	}
	return spec
}

func TestTaskModeHandoffRetentionAndRunsAreImmutable(t *testing.T) {
	ctx := context.Background()
	store, client := newCRTestStore()
	spec := StoredSpec{Name: "handoff-test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Mode: "task"}
	if err := store.Reserve(ctx, spec, "request"); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveTaskModeHandoff(ctx, spec.ID, 1, TaskHandoff{State: TaskHandoffSubmitted, Outcome: TaskHandoffCompleted, Body: "first run"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveTaskModeHandoff(ctx, spec.ID, 1, TaskHandoff{State: TaskHandoffSubmitted, Outcome: TaskHandoffFailed, Body: "replacement"}); err != nil {
		t.Fatal(err)
	}
	first, err := store.TaskModeHandoff(ctx, spec.ID, 1)
	if err != nil || first.Body != "first run" {
		t.Fatalf("run 1 was replaced: %+v, %v", first, err)
	}
	if err := store.SaveTaskModeHandoff(ctx, spec.ID, 2, TaskHandoff{State: TaskHandoffSubmitted, Outcome: TaskHandoffCompleted, Body: "second run"}); err != nil {
		t.Fatal(err)
	}
	first, err = store.TaskModeHandoff(ctx, spec.ID, 1)
	if err != nil || first.Body != "first run" {
		t.Fatalf("rerun changed run 1: %+v, %v", first, err)
	}
	if err := store.SaveTaskModeHandoff(ctx, spec.ID, 3, TaskHandoff{State: TaskHandoffDisabled, Outcome: TaskHandoffUnspecified}); err != nil {
		t.Fatal(err)
	}
	disabled, err := store.TaskModeHandoff(ctx, spec.ID, 3)
	if err != nil || disabled.State != TaskHandoffDisabled || disabled.Body != "" || disabled.CapturedAt == nil {
		t.Fatalf("disabled run record = %+v, %v", disabled, err)
	}
	for run := 4; run <= 21; run++ {
		if err := store.SaveTaskModeHandoff(ctx, spec.ID, run, TaskHandoff{State: TaskHandoffSubmitted, Outcome: TaskHandoffCompleted, Body: fmt.Sprintf("run %d", run)}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := client.CoreV1().ConfigMaps(storeTestNS).List(ctx, metav1.ListOptions{LabelSelector: taskHandoffLabel + "=true," + instanceIDLabel + "=" + spec.ID})
	if err != nil || len(list.Items) != 20 {
		t.Fatalf("kept %d ConfigMaps, err=%v; want 20", len(list.Items), err)
	}
	if _, err := store.TaskModeHandoff(ctx, spec.ID, 1); !apierrors.IsNotFound(err) {
		t.Fatalf("oldest run remained: %v", err)
	}
	if got, err := store.TaskModeHandoff(ctx, spec.ID, 2); err != nil || got.Body != "second run" {
		t.Fatalf("run 2 = %+v, %v", got, err)
	}
}

// Every StoredSpec field must survive spec -> CR -> spec, except
// TaskOutput (kept in its own ConfigMap) and the legacy repo fields (folded
// into Repos).
func TestCRConversionRoundTrip(t *testing.T) {
	want := fullSpec()
	want.ResourceLimitsCPU = "2"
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
		case "TaskOutput", "RepoURL", "RepoRef", "ReconcileError", "Deleting", "Backup", "BackupFill", "Restored", "RequestID", "ObservedRequest", "ReplacedStuckPods", "OpencodeTerminalEnabled", "OpencodeTerminalHost",
			"WorkloadPhase", "WorkloadMessage", "LastRunAgentImageCR", "Steps", "StepsRequest", "Conditions", "HostConflicts", "UpdatedBy", "RenderedWithCR", "BuildkitCertExpiresCR", "BuildkitIsolationCR", "ObservedTaskRun", "CapabilitiesStatus", "Stopped", "TaskEndedBy":
			continue
		}
		if v.Field(i).IsZero() {
			t.Errorf("fullSpec leaves %s unset -- set it and map it in specToCR/crToSpec", f)
		}
	}
}

func TestCRToSpecIncludesLastRunAgentImageStatus(t *testing.T) {
	cr := specToCR(fullSpec(), storeTestNS)
	cr.Status.LastRunAgentImage = "ghcr.io/anomalyco/opencode:1.19.6"
	got := crToSpec(cr)
	if got.LastRunAgentImageCR != cr.Status.LastRunAgentImage {
		t.Fatalf("last-run image = %q, want %q", got.LastRunAgentImageCR, cr.Status.LastRunAgentImage)
	}
}

func TestMigrateCredentialReferencesIdempotentAndDangling(t *testing.T) {
	ctx := context.Background()
	store, _ := newCRTestStore()
	first := StoredSpec{Name: "first", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", SSHCredentialName: "ssh-old", EnvCredentialNames: []string{"env-old", "missing"}, DockerConfigCredentialNames: []string{"registry-old"}, BuildkitEnabled: true}
	if err := store.Reserve(ctx, first, "r1"); err != nil {
		t.Fatal(err)
	}
	reader := migrationCredentialReader{
		byName: map[string]CredentialMetadata{
			"ssh-old":      {ID: "bcdfghjklmnp", Name: "ssh-old", Kind: "ssh", Owner: "none:"},
			"env-old":      {ID: "qrstvwxz2456", Name: "env-old", Kind: "env", Owner: "none:"},
			"registry-old": {ID: "bcdfghjklmnp", Name: "registry-old", Kind: "registry", Owner: "none:"},
		},
	}
	if err := store.MigrateCredentialReferences(ctx, reader); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, first.Name)
	if err != nil {
		t.Fatal(err)
	}
	if got.SSHCredentialID != "bcdfghjklmnp" || !reflect.DeepEqual(got.EnvCredentialIDs, []string{"qrstvwxz2456", ""}) || !reflect.DeepEqual(got.DockerConfigCredentialIDs, []string{"bcdfghjklmnp"}) || got.ToolsDeliveryMode != "copy" {

		t.Fatalf("migrated references = %+v", got)
	}
	if got.SSHCredentialName != first.SSHCredentialName || !reflect.DeepEqual(got.EnvCredentialNames, first.EnvCredentialNames) || !reflect.DeepEqual(got.DockerConfigCredentialNames, first.DockerConfigCredentialNames) {
		t.Fatalf("migration changed reference names: %+v", got)
	}
	if err := store.MigrateCredentialReferences(ctx, reader); err != nil {
		t.Fatal(err)
	}
	again, err := store.Get(ctx, first.Name)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, again) {
		t.Fatalf("second migration changed spec: before=%+v after=%+v", got, again)
	}

	dangling := StoredSpec{Name: "dangling", ID: "qrstvwxz2456", Namespace: "hive-qrstvwxz2456", SSHCredentialName: "gone", EnvCredentialNames: []string{"gone-env"}}
	if err := store.Reserve(ctx, dangling, "r2"); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateCredentialReferences(ctx, reader); err != nil {
		t.Fatal(err)
	}
	missing, err := store.Get(ctx, dangling.Name)
	if err != nil {
		t.Fatal(err)
	}
	if missing.SSHCredentialID != "" || len(missing.EnvCredentialIDs) != 0 || missing.SSHCredentialName != "gone" || !reflect.DeepEqual(missing.EnvCredentialNames, []string{"gone-env"}) {
		t.Fatalf("dangling references were not preserved with empty IDs: %+v", missing)
	}
	reader.byName["personal-gone-a"] = CredentialMetadata{ID: "bcdfghjklmnp", Name: "gone", Kind: "ssh", Owner: "local:alice"}
	reader.byName["personal-gone-b"] = CredentialMetadata{ID: "qrstvwxz2456", Name: "gone", Kind: "ssh", Owner: "local:bob"}
	if err := store.MigrateCredentialReferences(ctx, reader); err != nil {
		t.Fatalf("migration blocked by ambiguous personal credentials: %v", err)
	}
	stillDangling, err := store.Get(ctx, dangling.Name)
	if err != nil {
		t.Fatal(err)
	}
	if stillDangling.SSHCredentialName != "gone" || stillDangling.SSHCredentialID != "" {
		t.Fatalf("ambiguous personal credentials changed legacy name reference: %+v", stillDangling)
	}
}

type migrationCredentialReader struct{ byName map[string]CredentialMetadata }

func (r migrationCredentialReader) SSHMaterial(context.Context, string) (map[string]string, error) {
	return nil, nil
}
func (r migrationCredentialReader) EnvMaterial(context.Context, []string) (map[string]string, error) {
	return nil, nil
}
func (r migrationCredentialReader) MergedDockerConfigJSON(context.Context, []string) (string, error) {
	return "", nil
}
func (r migrationCredentialReader) FileMaterials(context.Context, []string) ([]credentials.FileMaterial, error) {
	return nil, nil
}
func (r migrationCredentialReader) CredentialKind(ctx context.Context, id string) (string, error) {
	meta, ok, err := r.CredentialByID(ctx, id)
	if !ok || err != nil {
		return "", err
	}
	return meta.Kind, nil
}
func (r migrationCredentialReader) CredentialByID(_ context.Context, id string) (CredentialMetadata, bool, error) {
	for _, item := range r.byName {
		if item.ID == id {
			return item, true, nil
		}
	}
	return CredentialMetadata{}, false, nil
}
func (r migrationCredentialReader) CredentialByName(_ context.Context, name string) (CredentialMetadata, bool, error) {
	item, ok := r.byName[name]
	return item, ok, nil
}
func (r migrationCredentialReader) CredentialByNameForOwner(_ context.Context, name, owner string) (CredentialMetadata, bool, error) {
	var found CredentialMetadata
	for _, item := range r.byName {
		if item.Name != name || effectiveOwner(item.Owner) != effectiveOwner(owner) {
			continue
		}
		if found.ID != "" {
			return CredentialMetadata{}, false, fmt.Errorf("credential name is ambiguous")
		}
		found = item
	}
	return found, found.ID != "", nil
}
func (r migrationCredentialReader) ResolveCredentialName(_ context.Context, name string, _ []string) (CredentialMetadata, bool, error) {
	item, ok := r.byName[name]
	return item, ok, nil
}
func (r migrationCredentialReader) AccessibleCredentialIDs(_ context.Context, owner string) ([]string, error) {
	ids := make([]string, 0, len(r.byName))
	for _, item := range r.byName {
		if item.Owner == "" || item.Owner == owner || item.Shared {
			ids = append(ids, item.ID)
		}
	}
	return ids, nil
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
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Provisioning: true, Owner: "local:testuser"}
	if err := store.Reserve(ctx, spec, "r1"); err != nil {
		t.Fatal(err)
	}

	claimName := ownerNameClaimName(ownerKey(effectiveOwner(spec.Owner)), spec.Name)
	claim, err := client.CoreV1().ConfigMaps(storeTestNS).Get(ctx, claimName, metav1.GetOptions{})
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

func TestDeletionProtectionAnnotationAndSaveSpecPreservation(t *testing.T) {
	store, _ := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "protected", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, DeletionProtection: true}
	if err := store.Reserve(ctx, spec, "request-1"); err != nil {
		t.Fatal(err)
	}
	cr, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Annotations[deletionProtectionAnnotation] != "true" {
		t.Fatalf("annotation = %q", cr.Annotations[deletionProtectionAnnotation])
	}
	if err := store.SaveSpec(ctx, spec, "request-2"); err != nil {
		t.Fatal(err)
	}
	cr, err = store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Annotations[deletionProtectionAnnotation] != "true" {
		t.Fatalf("SaveSpec lost protection annotation: %#v", cr.Annotations)
	}
	if err := store.SetDeletionProtection(ctx, spec.ID, true, "local:alice"); err != nil {
		t.Fatal(err)
	}
	cr, err = store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Annotations[updatedByAnnotation] != "local:alice" || cr.Annotations[updatedAtAnnotation] == "" {
		t.Fatalf("toggle stamps = %#v", cr.Annotations)
	}
	if err := store.RequestDelete(ctx, cr, "request-3"); !errors.Is(err, ErrDeletionProtected) {
		t.Fatalf("RequestDelete error = %v", err)
	}
	cr, err = store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.DeletionTimestamp != nil {
		t.Fatal("protected CR acquired deletionTimestamp")
	}
	p := NewProvisioner(nil, nil, nil, nil, store, nil, nil, nil, ProvisionerConfig{}, nil)
	keyClient := fake.NewSimpleClientset()
	keys := apikeys.NewStore(keyClient, "agenthive")
	p.SetInstanceKeyStore(keys)
	if _, err := keys.IssueInstanceKey(ctx, spec.ID, spec.Namespace, "agenthive-access: orchestrator"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Delete(ctx, spec, false); !errors.Is(err, ErrDeletionProtected) {
		t.Fatalf("Delete error = %v", err)
	}
	if _, err := keyClient.CoreV1().Secrets(spec.Namespace).Get(ctx, "agenthive-access", metav1.GetOptions{}); err != nil {
		t.Fatalf("refused delete revoked the instance key: %v", err)
	}
	cr, err = store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.DeletionTimestamp != nil {
		t.Fatal("Provisioner.Delete set deletionTimestamp for protected instance")
	}
}

func TestSetTagsReplacesOnlyTagLabels(t *testing.T) {
	store, _ := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "tagged", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Tags: []string{"old", "team:old"}, ParentID: "qrstvwxz2456", Owner: "local:alice"}
	if err := store.Reserve(ctx, spec, "request-1"); err != nil {
		t.Fatal(err)
	}
	cr, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	cr.Labels["tag.agenthive.io/stale"] = "yes"
	cr.Annotations["custom.example/keep"] = "value"
	u, err := toUnstructured(cr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.crs().Update(ctx, u, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTags(ctx, spec.ID, []string{"new", "team:payments"}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	base := recordLabels(spec)
	for key, want := range map[string]string{"tag.agenthive.io/new": "", "tag.agenthive.io/team": "payments", ownerLabel: base[ownerLabel], "agenthive.io/parent": spec.ParentID, managedByLabel: managedByValue} {
		if got.Labels[key] != want {
			t.Errorf("label %s = %q, want %q", key, got.Labels[key], want)
		}
	}
	if _, ok := got.Labels["tag.agenthive.io/stale"]; ok {
		t.Error("stale tag label remains")
	}
	if got.Annotations["custom.example/keep"] != "value" {
		t.Errorf("custom annotation was changed: %#v", got.Annotations)
	}
}

func TestSetDeletionProtectionRejectsDeletingRecord(t *testing.T) {
	store, _ := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "deleting", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	if err := store.Reserve(ctx, spec, "request-1"); err != nil {
		t.Fatal(err)
	}
	cr, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	stamp := metav1.Now()
	cr.DeletionTimestamp = &stamp
	u, err := toUnstructured(cr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.crs().Update(ctx, u, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetDeletionProtection(ctx, spec.ID, true, "local:alice"); !errors.Is(err, ErrDeleting) {
		t.Fatalf("SetDeletionProtection error = %v", err)
	}
}

func TestSetDeletionProtectionRetriesResourceVersionMismatch(t *testing.T) {
	store, _ := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "retry-protection", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	if err := store.Reserve(ctx, spec, "request-1"); err != nil {
		t.Fatal(err)
	}
	dyn := store.dyn.(*dynamicfake.FakeDynamicClient)
	patches := 0
	dyn.PrependReactor("patch", "agentinstances", func(ktesting.Action) (bool, runtime.Object, error) {
		patches++
		if patches == 1 {
			return true, nil, staleResourceVersionError(spec.ID)
		}
		return false, nil, nil
	})
	if err := store.SetDeletionProtection(ctx, spec.ID, true, "local:alice"); err != nil {
		t.Fatalf("SetDeletionProtection: %v", err)
	}
	cr, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if patches != 2 || cr.Annotations[deletionProtectionAnnotation] != "true" {
		t.Fatalf("patches=%d protection=%q; want 2 patches and true", patches, cr.Annotations[deletionProtectionAnnotation])
	}
}

func TestSetDeletionProtectionExhaustedRetriesReturnsConflict(t *testing.T) {
	store, _ := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "retry-protection", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	if err := store.Reserve(ctx, spec, "request-1"); err != nil {
		t.Fatal(err)
	}
	patches := 0
	store.dyn.(*dynamicfake.FakeDynamicClient).PrependReactor("patch", "agentinstances", func(ktesting.Action) (bool, runtime.Object, error) {
		patches++
		return true, nil, staleResourceVersionError(spec.ID)
	})
	if err := store.SetDeletionProtection(ctx, spec.ID, true, "local:alice"); !errors.Is(err, ErrConflict) {
		t.Fatalf("SetDeletionProtection error = %v, want ErrConflict", err)
	}
	if patches != 5 {
		t.Fatalf("patches = %d, want 5", patches)
	}
}

func TestSetDeletionProtectionDetectsDeletionBetweenRetries(t *testing.T) {
	store, _ := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "retry-protection", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	if err := store.Reserve(ctx, spec, "request-1"); err != nil {
		t.Fatal(err)
	}
	patches := 0
	gets := 0
	dyn := store.dyn.(*dynamicfake.FakeDynamicClient)
	cr, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	stamp := metav1.Now()
	cr.DeletionTimestamp = &stamp
	deleting, err := toUnstructured(cr)
	if err != nil {
		t.Fatal(err)
	}
	dyn.PrependReactor("get", "agentinstances", func(action ktesting.Action) (bool, runtime.Object, error) {
		// SetDeletionProtection's initial GET succeeds, then its retry GET
		// observes a record that became deleting after the failed patch.
		if action.(ktesting.GetAction).GetName() != spec.ID {
			return false, nil, nil
		}
		if gets++; gets == 1 {
			return false, nil, nil
		}
		return true, deleting.DeepCopyObject(), nil
	})
	dyn.PrependReactor("patch", "agentinstances", func(ktesting.Action) (bool, runtime.Object, error) {
		patches++
		return true, nil, staleResourceVersionError(spec.ID)
	})
	if err := store.SetDeletionProtection(ctx, spec.ID, true, "local:alice"); !errors.Is(err, ErrDeleting) {
		t.Fatalf("SetDeletionProtection error = %v, want ErrDeleting", err)
	}
	if patches != 1 {
		t.Fatalf("patches = %d, want 1", patches)
	}
}

// staleResourceVersionError is what a real API server (k8s-03, 2026-12-02)
// returns for a failed JSON Patch "test" op: 422 Invalid, generic message,
// empty details.
func staleResourceVersionError(string) error {
	return &apierrors.StatusError{ErrStatus: metav1.Status{
		Status:  metav1.StatusFailure,
		Code:    422,
		Reason:  metav1.StatusReasonInvalid,
		Message: "the server rejected our request due to an error in our request",
		Details: &metav1.StatusDetails{},
	}}
}

// celValidationError is the shape of a schema/CEL validation failure: also
// 422 Invalid, but with the kind, name and field causes filled in.
func celValidationError(id string) error {
	return apierrors.NewInvalid(schema.GroupKind{Group: agentInstanceGVR.Group, Kind: "AgentInstance"}, id, field.ErrorList{
		field.Invalid(field.NewPath("spec"), "", "mode is immutable"),
	})
}

func TestIsPatchTestFailure(t *testing.T) {
	if !isPatchTestFailure(staleResourceVersionError("x")) {
		t.Error("failed test op not recognized")
	}
	if isPatchTestFailure(celValidationError("x")) {
		t.Error("validation error mistaken for a failed test op")
	}
	if isPatchTestFailure(errors.New("boom")) {
		t.Error("plain error mistaken for a failed test op")
	}
}

func TestSetDeletionProtectionReturnsValidationErrorWithoutRetry(t *testing.T) {
	store, _ := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "retry-protection", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	if err := store.Reserve(ctx, spec, "request-1"); err != nil {
		t.Fatal(err)
	}
	patches := 0
	store.dyn.(*dynamicfake.FakeDynamicClient).PrependReactor("patch", "agentinstances", func(ktesting.Action) (bool, runtime.Object, error) {
		patches++
		return true, nil, celValidationError(spec.ID)
	})
	err := store.SetDeletionProtection(ctx, spec.ID, true, "local:alice")
	if err == nil || errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) || !apierrors.IsInvalid(err) {
		t.Fatalf("SetDeletionProtection error = %v, want the validation error itself", err)
	}
	if patches != 1 {
		t.Fatalf("patches = %d, want 1 (no retry on a validation error)", patches)
	}
}

func TestSaveSpecValidationErrorIsNotNotFound(t *testing.T) {
	store, _ := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "spec-validation", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	if err := store.Reserve(ctx, spec, "request-1"); err != nil {
		t.Fatal(err)
	}
	store.dyn.(*dynamicfake.FakeDynamicClient).PrependReactor("patch", "agentinstances", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, celValidationError(spec.ID)
	})
	err := store.SaveSpec(ctx, spec, "request-2")
	if err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "mode is immutable") {
		t.Fatalf("SaveSpec error = %v, want the validation message, not ErrNotFound", err)
	}
}

func TestRequestDeleteUsesResourceVersionPrecondition(t *testing.T) {
	store, _ := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "race", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	if err := store.Reserve(ctx, spec, "request-1"); err != nil {
		t.Fatal(err)
	}
	cr, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	cr.ResourceVersion = "rv-7"
	u, err := toUnstructured(cr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.crs().Update(ctx, u, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	dyn := store.dyn.(*dynamicfake.FakeDynamicClient)
	dyn.PrependReactor("delete", "agentinstances", func(action ktesting.Action) (bool, runtime.Object, error) {
		options := action.(ktesting.DeleteAction).GetDeleteOptions()
		if options.Preconditions == nil || options.Preconditions.ResourceVersion == nil || *options.Preconditions.ResourceVersion != "rv-7" {
			t.Errorf("delete preconditions = %#v, want resourceVersion rv-7", options.Preconditions)
		}
		return true, nil, apierrors.NewConflict(agentInstanceGVR.GroupResource(), spec.ID, errors.New("concurrent protection change"))
	})
	cr, err = store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	err = store.RequestDelete(ctx, cr, "request-2")
	if !apierrors.IsConflict(err) {
		t.Fatalf("RequestDelete error = %v, want conflict", err)
	}
	latest, getErr := store.GetCR(ctx, spec.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if latest.Annotations[requestAnnotation] != "request-1" || latest.DeletionTimestamp != nil {
		t.Fatalf("conflicted delete mutated live CR: annotations=%#v deletionTimestamp=%v", latest.Annotations, latest.DeletionTimestamp)
	}
}

func TestRequestDeleteRetriesUnprotectedResourceVersionConflict(t *testing.T) {
	store, _ := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "retry-delete", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	if err := store.Reserve(ctx, spec, "request-1"); err != nil {
		t.Fatal(err)
	}
	dyn := store.dyn.(*dynamicfake.FakeDynamicClient)
	deletes := 0
	dyn.PrependReactor("delete", "agentinstances", func(ktesting.Action) (bool, runtime.Object, error) {
		deletes++
		if deletes == 1 {
			return true, nil, apierrors.NewConflict(agentInstanceGVR.GroupResource(), spec.ID, errors.New("status update raced delete"))
		}
		return false, nil, nil
	})
	cr, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RequestDelete(ctx, cr, "request-2"); err != nil {
		t.Fatalf("RequestDelete error = %v, want successful retry", err)
	}
	if deletes != 2 {
		t.Fatalf("delete attempts = %d, want 2", deletes)
	}
}

func TestRequestDeleteIgnoresMissingRequestStamp(t *testing.T) {
	store, _ := newCRTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "fast-delete", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	if err := store.Reserve(ctx, spec, "request-1"); err != nil {
		t.Fatal(err)
	}
	dyn := store.dyn.(*dynamicfake.FakeDynamicClient)
	dyn.PrependReactor("patch", "agentinstances", func(action ktesting.Action) (bool, runtime.Object, error) {
		patch := action.(ktesting.PatchAction).GetPatch()
		if strings.Contains(string(patch), requestAnnotation) {
			return true, nil, apierrors.NewNotFound(agentInstanceGVR.GroupResource(), spec.ID)
		}
		return false, nil, nil
	})
	cr, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RequestDelete(ctx, cr, "request-2"); err != nil {
		t.Fatalf("RequestDelete error = %v, want accepted delete despite vanished record", err)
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
	// Use the legacy claim name for backward compat in tests.
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: nameClaimName(name), Namespace: storeTestNS, CreationTimestamp: metav1.NewTime(created)},
		Data:       map[string]string{nameClaimIDKey: id},
	}
}

func ownerClaimCM(owner, name, id string, created time.Time) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: ownerNameClaimName(ownerKey(effectiveOwner(owner)), name), Namespace: storeTestNS, CreationTimestamp: metav1.NewTime(created)},
		Data:       map[string]string{nameClaimIDKey: id},
	}
}

func TestStoreStaleClaim(t *testing.T) {
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Owner: "local:testuser"}

	// A claim from a create that died before its CR existed, long enough
	// ago: replaced.
	store, _ := newCRTestStore(ownerClaimCM("local:testuser", "dev", "zzzzzzzzzzzz", time.Now().Add(-time.Hour)))
	if err := store.Reserve(ctx, spec, "r1"); err != nil {
		t.Fatalf("Reserve over a stale claim: %v", err)
	}
	if got, err := store.Get(ctx, "dev"); err != nil || got.ID != spec.ID {
		t.Fatalf("Get = %+v, %v", got, err)
	}

	// A fresh claim without a CR: that create may still be running.
	store, _ = newCRTestStore(ownerClaimCM("local:testuser", "dev", "zzzzzzzzzzzz", time.Now()))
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
	if _, err := store.client.CoreV1().ConfigMaps(storeTestNS).Create(ctx, ownerClaimCM("local:testuser", "dev", owner.ID, time.Now().Add(-time.Hour)), metav1.CreateOptions{}); err != nil {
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
	if !crToSpec(after).BrowserEnabled {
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
		ObjectMeta: metav1.ObjectMeta{Name: oldRecordPrefix + spec.Name, Namespace: storeTestNS, Labels: l},
		Data:       map[string]string{storeConfigMapKind: string(raw)},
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

func TestRemoveConfigMapRecords(t *testing.T) {
	ctx := context.Background()
	migrated := map[string]string{migratedLabel: "true"}
	unrelated := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "instance-notes", Namespace: storeTestNS,
		Labels: map[string]string{managedByLabel: managedByValue}}, Data: map[string]string{"x": "y"}}

	t.Run("deletes migrated records only", func(t *testing.T) {
		client := fake.NewSimpleClientset(
			recordCM(StoredSpec{Name: "a", ID: "aaaaaaaa", Namespace: "hive-aaaaaaaa"}, migrated),
			recordCM(StoredSpec{Name: "b", ID: "bbbbbbbb", Namespace: "hive-bbbbbbbb"}, migrated),
			unrelated,
		)
		store := NewStore(client, newFakeDynamic(), storeTestNS)
		if err := store.RemoveConfigMapRecords(ctx); err != nil {
			t.Fatal(err)
		}
		list, _ := client.CoreV1().ConfigMaps(storeTestNS).List(ctx, metav1.ListOptions{})
		if len(list.Items) != 1 || list.Items[0].Name != "instance-notes" {
			t.Fatalf("left %d ConfigMaps (%v), want only the unrelated one", len(list.Items), list.Items)
		}
	})

	t.Run("refuses, changing nothing, when a record was never migrated", func(t *testing.T) {
		client := fake.NewSimpleClientset(
			recordCM(StoredSpec{Name: "a", ID: "aaaaaaaa", Namespace: "hive-aaaaaaaa"}, migrated),
			recordCM(StoredSpec{Name: "skipped", ID: "cccccccc", Namespace: "hive-cccccccc"}, nil),
			recordCM(StoredSpec{Name: "ancient"}, nil), // pre-v0.3.0: no namespace
		)
		store := NewStore(client, newFakeDynamic(), storeTestNS)
		err := store.RemoveConfigMapRecords(ctx)
		if err == nil {
			t.Fatal("want an error for unmigrated records")
		}
		for _, want := range []string{"instance-skipped", "v0.4.0", "instance-ancient", "agentic-migrate-v0.3.md"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error doesn't mention %q: %v", want, err)
			}
		}
		list, _ := client.CoreV1().ConfigMaps(storeTestNS).List(ctx, metav1.ListOptions{})
		if len(list.Items) != 3 {
			t.Fatalf("%d ConfigMaps left, want all 3 untouched", len(list.Items))
		}
	})
}
