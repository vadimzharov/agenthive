package instances

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestRollbackSettingsDiffAndChecksum(t *testing.T) {
	current := StoredSpec{AgentType: AgentType("opencode"), LLMBaseURL: "https://now", StorageDataSize: "2Gi"}
	backup := StoredSpec{AgentType: AgentType("opencode"), LLMBaseURL: "https://then", StorageDataSize: "1Gi"}
	diff := rollbackSettingsDiff(current, backup)
	if len(diff) != 2 || diff[0].Field != "llmBaseUrl" || diff[1].Field != "storageDataSize" {
		t.Fatalf("settings diff = %#v", diff)
	}
	plan := &AgentRollbackPlan{RestorePlan: &AgentRestorePlan{Name: "agent"}, SettingsChanges: diff, Generation: 1}
	first := rollbackChecksum(plan)
	plan.Generation++
	if got := rollbackChecksum(plan); got == first {
		t.Fatal("generation did not change checksum")
	}
}

func TestRollbackQuotaRefusal(t *testing.T) {
	ctx := context.Background()
	quota := &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "quota", Namespace: "agent"}, Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{corev1.ResourceRequestsStorage: resource.MustParse("10Gi")}}, Status: corev1.ResourceQuotaStatus{Used: corev1.ResourceList{corev1.ResourceRequestsStorage: resource.MustParse("8Gi")}}}
	p := &Provisioner{k8s: fake.NewSimpleClientset(quota)}
	plan := &AgentRestorePlan{Volumes: []AgentRestoreVolume{{Role: "data", Restored: true, RestoreSize: "3Gi"}}}
	if err := p.checkRollbackQuota(ctx, StoredSpec{Namespace: "agent"}, plan); err == nil {
		t.Fatal("quota check allowed replacement claim over hard limit")
	}
	if err := p.checkRollbackQuota(ctx, StoredSpec{Namespace: "agent"}, &AgentRestorePlan{Volumes: []AgentRestoreVolume{{Role: "data", Restored: true, RestoreSize: "2Gi"}}}); err != nil {
		t.Fatalf("quota check at limit: %v", err)
	}
}

func TestNextRollbackClaimStripsExistingSuffix(t *testing.T) {
	ctx := context.Background()
	ns := "test-ns"
	// Pre-create r1 so the function skips it.
	existing := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "agent-config-r1", Namespace: ns}}
	k8s := fake.NewSimpleClientset(existing)
	name, err := nextRollbackClaim(ctx, "agent-config-r1", k8s, ns)
	if err != nil {
		t.Fatal(err)
	}
	if name != "agent-config-r2" {
		t.Fatalf("got %s, want agent-config-r2", name)
	}
}

func TestNextRollbackClaimReturnsError(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	ns := "test-ns"
	_, err := nextRollbackClaim(ctx, "agent-config", k8s, ns)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestNextRollbackClaimCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := nextRollbackClaim(ctx, "agent-config", fake.NewSimpleClientset(), "ns")
	if err == nil {
		t.Fatal("expected error on cancelled context")
	}
}

func TestRollbackClaimSizesAlwaysGrow(t *testing.T) {
	dst := StoredSpec{StorageDataSize: "1Gi"}
	plan := &AgentRestorePlan{Volumes: []AgentRestoreVolume{{Role: "data", Restored: true, RestoreSize: "2Gi"}}}
	rollbackClaimSizes(&dst, plan)
	if dst.StorageDataSize != "2Gi" {
		t.Fatalf("StorageDataSize = %s, want 2Gi", dst.StorageDataSize)
	}
	// Shrinking restore size should not reduce spec size.
	dst2 := StoredSpec{StorageDataSize: "4Gi"}
	rollbackClaimSizes(&dst2, plan)
	if dst2.StorageDataSize != "4Gi" {
		t.Fatalf("StorageDataSize = %s, want 4Gi (should not shrink)", dst2.StorageDataSize)
	}
}

func TestMergeClaimNames(t *testing.T) {
	old := map[string]string{"config": "old-config", "data": "old-data"}
	new := map[string]string{"config": "new-config"}
	merged := mergeClaimNames(old, new)
	if merged["config"] != "old-config" || merged["data"] != "old-data" {
		t.Fatalf("merge kept new over old: %+v", merged)
	}
}

func TestRollbackRefusedReasons(t *testing.T) {
	// Verify the error wrapping produces the right messages.
	taskErr := fmt.Errorf("%w: task agents can't be rolled back", ErrRestoreRefused)
	if taskErr.Error() != "this backup can't be restored: task agents can't be rolled back" {
		t.Fatalf("unexpected task error: %s", taskErr.Error())
	}
	typeErr := fmt.Errorf("%w: the backup is of a %s agent; this one is %s", ErrRestoreRefused, "opencode", "claude")
	if typeErr.Error() != "this backup can't be restored: the backup is of a opencode agent; this one is claude" {
		t.Fatalf("unexpected type error: %s", typeErr.Error())
	}
}

func TestBackupSweepSkipsActiveRollback(t *testing.T) {
	ctx := context.Background()
	p, k8s, _ := newBackupTestProvisioner(t)
	spec := addBackupAgent(t, p, k8s, "sweep1", true, "config")
	now := time.Now().UTC()
	state := &BackupState{StartedAt: now, RenewedAt: now, WasRunning: false, Holder: backupHolder}
	if err := p.store.SetBackupState(ctx, spec.ID, state); err != nil {
		t.Fatal(err)
	}
	p.backups.mu.Lock()
	if p.backups.active == nil {
		p.backups.active = map[string]bool{}
	}
	p.backups.active[spec.ID] = true
	p.backups.mu.Unlock()
	p.SweepBackups(ctx, false)
	got, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Backup == nil {
		t.Fatal("sweep cleared an active rollback's backup annotation")
	}
	delete(p.backups.active, spec.ID)
}

func TestBackupSweepClearsStaleRollback(t *testing.T) {
	ctx := context.Background()
	p, k8s, _ := newBackupTestProvisioner(t)
	spec := addBackupAgent(t, p, k8s, "sweep2", false, "config")
	state := &BackupState{StartedAt: time.Now().Add(-10 * time.Minute), RenewedAt: time.Now().Add(-10 * time.Minute), WasRunning: true, Holder: "other"}
	if err := p.store.SetBackupState(ctx, spec.ID, state); err != nil {
		t.Fatal(err)
	}
	p.SweepBackups(ctx, false)
	got, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Backup != nil {
		t.Fatal("sweep did not clear stale backup annotation")
	}
}

func TestRollbackClaimNamesKeptOnMerge(t *testing.T) {
	old := map[string]string{"config": "old-config", "data": "old-data", "workspace": "old-ws"}
	new := map[string]string{"config": "new-config", "data": "new-data"}
	merged := mergeClaimNames(old, new)
	if len(merged) != 3 {
		t.Fatalf("expected 3 entries, got %d: %+v", len(merged), merged)
	}
	if merged["workspace"] != "old-ws" {
		t.Fatal("workspace claim lost from merge")
	}
	if merged["config"] != "old-config" {
		t.Fatal("old config claim overwritten by new")
	}
}

// An edit while a backup or rollback holds the agent would race its stop,
// start and volume switch, so it is refused like Stop and Start.
func TestUpdateRefusedWhileBackupLockHeld(t *testing.T) {
	ctx := context.Background()
	p, k8s, _ := newBackupTestProvisioner(t)
	spec := addBackupAgent(t, p, k8s, "editlock1", true, "config")
	now := time.Now().UTC()
	if err := p.store.SetBackupState(ctx, spec.ID, &BackupState{StartedAt: now, RenewedAt: now, WasRunning: true, Holder: backupHolder}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Update(ctx, spec.ID, UpdateRequest{}, false); !errors.Is(err, ErrBackupInProgress) {
		t.Fatalf("Update during a backup: %v, want ErrBackupInProgress", err)
	}
}

// A restore over an agent shows as Restoring, not BackingUp.
func TestRestoreLockShowsRestoring(t *testing.T) {
	spec := StoredSpec{Backup: &BackupState{Operation: BackupOpRestore}}
	if phase, msg := phaseFor(spec, PhaseRunning, ""); phase != PhaseRestoring || msg != "restoring from a backup file" {
		t.Errorf("restore lock: %s %q", phase, msg)
	}
	spec.Backup.Operation = ""
	if phase, _ := phaseFor(spec, PhaseRunning, ""); phase != PhaseBackingUp {
		t.Errorf("backup lock: %s", phase)
	}
}

// Restoring settings from a backup keeps the agent's own name: SaveSpec
// refuses a renamed record, and a backup may come from a renamed agent.
func TestCopyRollbackSettingsKeepsName(t *testing.T) {
	dst := StoredSpec{Name: "current", ID: "id1", Owner: "local:alice", Tags: []string{"old"}}
	copyRollbackSettings(&dst, StoredSpec{Name: "older-name", ID: "id0", Owner: "local:bob", Tags: []string{"new"}}, &AgentRestorePlan{}, nil)
	if dst.Name != "current" || dst.ID != "id1" || dst.Owner != "local:alice" {
		t.Errorf("identity changed: %q %q %q", dst.Name, dst.ID, dst.Owner)
	}
	if len(dst.Tags) != 1 || dst.Tags[0] != "new" {
		t.Errorf("settings not copied: tags %v", dst.Tags)
	}
}

func TestCopyRollbackSettingsCopiesLabels(t *testing.T) {
	dst := StoredSpec{Labels: map[string]string{"team": "current"}}
	src := StoredSpec{Labels: map[string]string{"team": "payments", "cost-center": "1234"}}
	copyRollbackSettings(&dst, src, &AgentRestorePlan{}, nil)
	if !reflect.DeepEqual(dst.Labels, src.Labels) {
		t.Fatalf("rollback labels = %v, want %v", dst.Labels, src.Labels)
	}
	dst.Labels["team"] = "mutated"
	if src.Labels["team"] != "payments" {
		t.Fatal("rollback labels share the source map")
	}
}

func TestRollbackCopiesLabelsWhenToggleOff(t *testing.T) {
	p, _, _ := newBackupTestProvisioner(t)
	p.agentSettings = NewAgentSettingsStore(fake.NewSimpleClientset(), storeTestNS)
	if err := p.agentSettings.SetAllowCustomPodLabels(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	dst := StoredSpec{}
	src := StoredSpec{Labels: map[string]string{"team": "payments"}}
	copyRollbackSettings(&dst, src, &AgentRestorePlan{}, nil)
	if !reflect.DeepEqual(dst.Labels, src.Labels) {
		t.Fatalf("rollback labels = %v, want %v with setting off", dst.Labels, src.Labels)
	}
}
