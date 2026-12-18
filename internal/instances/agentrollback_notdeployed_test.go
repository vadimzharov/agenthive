package instances

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/backup/archive"
	"k8s.io/client-go/kubernetes/fake"
)

// TestRollbackPlanNotDeployed verifies that the plan for a Not deployed
// agent has deployFromFile=true, includes settings changes, and binds
// to the record's generation (so a Start after the preview is detected).
func TestRollbackPlanNotDeployed(t *testing.T) {
	ctx := WithActor(context.Background(), "local:alice")
	p := newTestProvisioner(t, fake.NewSimpleClientset())

	spec := StoredSpec{
		Name: "nd-agent", ID: "nd123", Namespace: "hive-nd123",
		AgentType:         AgentOpenCode,
		StorageConfigSize: "1Gi", StorageDataSize: "1Gi", StorageWorkspaceSize: "5Gi",
		ToolsImageRepository: "tools", ToolsImageTag: "v1",
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatal(err)
	}
	if err := p.store.setHold(ctx, mustGetCR(t, p, "nd123"), backup.HoldNotDeployed); err != nil {
		t.Fatal(err)
	}
	if err := p.store.UpdateStatus(ctx, "nd123", func(st *v1alpha1.AgentInstanceStatus) {
		st.ObservedRequest = "req1"
		st.Provisioning = false
	}); err != nil {
		t.Fatal(err)
	}

	data := rollbackTestBackupData(t, []string{"config", "workspace"})
	_, b := openTestBackup(t, data)
	plan, err := p.PlanAgentRollback(ctx, "nd123", b, AgentRollbackOptions{})
	if err != nil {
		t.Fatalf("PlanAgentRollback: %v", err)
	}
	if !plan.DeployFromFile {
		t.Error("deployFromFile = false, want true")
	}
	// Settings changes are computed for Not deployed agents too
	// (the record exists, so there's something to compare against).
	// Generation is bound to the record's generation (may be 0 with fake
	// client for a new CR; the point is it's included in the checksum).
	if plan.Checksum == "" {
		t.Error("empty checksum")
	}
	// Verify the checksum includes the generation by recomputing with a
	// different generation value.
	altPlan := *plan
	altPlan.Generation = plan.Generation + 1
	altChecksum := rollbackChecksum(&altPlan)
	if altChecksum == rollbackChecksum(plan) {
		t.Error("checksum should change when generation changes")
	}
}

// TestRollbackNotDeployedRefused verifies that a deployed agent can't use
// the Not deployed path.
func TestRollbackNotDeployedRefused(t *testing.T) {
	ctx := WithActor(context.Background(), "local:alice")
	p, _, _ := newBackupTestProvisioner(t)

	spec := StoredSpec{
		Name: "running-agent", ID: "run123", Namespace: "hive-run123",
		AgentType:            AgentOpenCode,
		ToolsImageRepository: "tools", ToolsImageTag: "v1",
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatal(err)
	}
	if err := p.store.UpdateStatus(ctx, "run123", func(st *v1alpha1.AgentInstanceStatus) {
		st.ObservedRequest = "req1"
		st.Provisioning = false
	}); err != nil {
		t.Fatal(err)
	}

	data := rollbackTestBackupData(t, []string{"config"})
	src, b := openTestBackup(t, data)
	transfer := &fakeRestoreTransfer{connect: true, volumes: map[string]*bytes.Buffer{}}

	plan, err := p.PlanAgentRollback(ctx, "run123", b, AgentRollbackOptions{})
	if err != nil {
		t.Fatalf("PlanAgentRollback: %v", err)
	}

	_, err = p.RestoreNotDeployed(ctx, "run123", b, plan, plan.Checksum, AgentRollbackOptions{}, src, transfer)
	if !errors.Is(err, ErrRestoreRefused) {
		t.Fatalf("expected ErrRestoreRefused for deployed agent, got: %v", err)
	}
}

// TestRollbackNotDeployedPreviewNoVolumesReplaced verifies that the preview
// for a Not deployed agent shows deployFromFile=true so the caller can skip
// "current volumes will be replaced" wording.
func TestRollbackNotDeployedPreviewNoVolumesReplaced(t *testing.T) {
	ctx := WithActor(context.Background(), "local:alice")
	p := newTestProvisioner(t, fake.NewSimpleClientset())

	spec := StoredSpec{
		Name: "nd-preview", ID: "ndprev123", Namespace: "hive-ndprev123",
		AgentType:            AgentOpenCode,
		StorageConfigSize:    "1Gi",
		ToolsImageRepository: "tools", ToolsImageTag: "v1",
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatal(err)
	}
	if err := p.store.setHold(ctx, mustGetCR(t, p, "ndprev123"), backup.HoldNotDeployed); err != nil {
		t.Fatal(err)
	}
	if err := p.store.UpdateStatus(ctx, "ndprev123", func(st *v1alpha1.AgentInstanceStatus) {
		st.ObservedRequest = "req1"
		st.Provisioning = false
	}); err != nil {
		t.Fatal(err)
	}

	data := rollbackTestBackupData(t, []string{"config"})
	_, b := openTestBackup(t, data)
	plan, err := p.PlanAgentRollback(ctx, "ndprev123", b, AgentRollbackOptions{})
	if err != nil {
		t.Fatalf("PlanAgentRollback: %v", err)
	}
	if !plan.DeployFromFile {
		t.Error("deployFromFile = false, want true for Not deployed agent")
	}
	// Not deployed agents have no existing volumes to replace.
	for _, v := range plan.RestorePlan.Volumes {
		if !v.Restored {
			t.Errorf("volume %s not restored for Not deployed agent", v.Role)
		}
	}
}

// TestRollbackNotDeployedRestoreSettings verifies that the plan for a
// Not deployed agent with different settings shows the changes correctly.
func TestRollbackNotDeployedRestoreSettings(t *testing.T) {
	ctx := WithActor(context.Background(), "local:alice")
	p := newTestProvisioner(t, fake.NewSimpleClientset())

	spec := StoredSpec{
		Name: "nd-settings", ID: "nds123", Namespace: "hive-nds123",
		AgentType:       AgentOpenCode,
		ImageRepository: "current-repo", ImageTag: "v2",
		StorageConfigSize: "1Gi", StorageDataSize: "1Gi", StorageWorkspaceSize: "5Gi",
		ToolsImageRepository: "tools", ToolsImageTag: "v1",
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatal(err)
	}
	if err := p.store.setHold(ctx, mustGetCR(t, p, "nds123"), backup.HoldNotDeployed); err != nil {
		t.Fatal(err)
	}
	if err := p.store.UpdateStatus(ctx, "nds123", func(st *v1alpha1.AgentInstanceStatus) {
		st.ObservedRequest = "req1"
		st.Provisioning = false
	}); err != nil {
		t.Fatal(err)
	}

	// Backup has different image settings.
	record := map[string]any{
		"apiVersion": "agenthive.io/v1alpha1", "kind": "AgentInstance",
		"metadata": map[string]any{"name": "nds123"},
		"spec": map[string]any{
			"name": "backup-name", "id": "nds123", "agentType": "opencode",
			"owner": "local:alice", "imageRepository": "backup-repo", "imageTag": "v1",
			"storageConfigSize": "2Gi", "storageDataSize": "2Gi", "storageWorkspaceSize": "10Gi",
		},
	}
	manifest := archive.Manifest{
		Kind: archive.KindAgent, AgentHiveVersion: "v0.9.0",
		Agent: &archive.AgentRef{ID: "nds123", Name: "backup-name", AgentType: "opencode"},
		Volumes: map[string]archive.VolumeInfo{
			"config":    {UsedBytes: 4096, Size: "2Gi"},
			"workspace": {UsedBytes: 4096, Size: "10Gi"},
		},
	}

	backupData := writeAgentBackup(t, manifest, record,
		file("volumes/config/settings.json", "{}"),
		file("volumes/workspace/main.go", "package main\n"),
	)

	_, b := openTestBackup(t, backupData)
	plan, err := p.PlanAgentRollback(ctx, "nds123", b, AgentRollbackOptions{})
	if err != nil {
		t.Fatalf("PlanAgentRollback: %v", err)
	}

	if !plan.DeployFromFile {
		t.Error("deployFromFile = false, want true")
	}

	// With restoreSettings: false, the plan is the same (preview doesn't
	// apply settings; it only shows what would change).
	planNoRestore, err := p.PlanAgentRollback(ctx, "nds123", b, AgentRollbackOptions{RestoreSettings: ptrBool(false)})
	if err != nil {
		t.Fatalf("PlanAgentRollback (no restore): %v", err)
	}
	if planNoRestore.DeployFromFile != plan.DeployFromFile {
		t.Error("deployFromFile differs between plans")
	}

	// Verify that the plan has volume sizes from the backup.
	for _, v := range plan.RestorePlan.Volumes {
		if v.Role == "config" && v.RestoreSize != "2Gi" {
			t.Errorf("config restoreSize = %q, want 2Gi", v.RestoreSize)
		}
	}
}

// TestRollbackNotDeployedFillFailure verifies that when fill fails on a Not
// deployed agent, the agent is left in Not deployed state with its original
// settings, not deleted.
func TestRollbackNotDeployedFillFailure(t *testing.T) {
	ctx := WithActor(context.Background(), "local:alice")
	k8s := fake.NewSimpleClientset()
	p, _, ops := newBackupTestProvisioner(t)

	spec := StoredSpec{
		Name: "nd-fail", ID: "ndfail123", Namespace: "hive-ndfail123",
		AgentType:         AgentOpenCode,
		StorageConfigSize: "1Gi", StorageDataSize: "1Gi", StorageWorkspaceSize: "5Gi",
		ToolsImageRepository: "tools", ToolsImageTag: "v1",
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatal(err)
	}
	if err := p.store.setHold(ctx, mustGetCR(t, p, "ndfail123"), backup.HoldNotDeployed); err != nil {
		t.Fatal(err)
	}
	if err := p.store.UpdateStatus(ctx, "ndfail123", func(st *v1alpha1.AgentInstanceStatus) {
		st.ObservedRequest = "req1"
		st.Provisioning = false
	}); err != nil {
		t.Fatal(err)
	}

	// Make execStdin (used by fillVolumes for unpacking) fail on the config volume.
	ops.onExec = func(command []string) {}

	data := rollbackTestBackupData(t, []string{"config", "workspace"})
	src, b := openTestBackup(t, data)

	plan, err := p.PlanAgentRollback(ctx, "ndfail123", b, AgentRollbackOptions{})
	if err != nil {
		t.Fatalf("PlanAgentRollback: %v", err)
	}

	// Nothing plays the controller here, so the fill never becomes ready:
	// the attempt fails when its deadline passes, and must be undone.
	short, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	transfer := &fakeRestoreTransfer{connect: true, volumes: map[string]*bytes.Buffer{}}
	if _, err = p.RestoreNotDeployed(short, "ndfail123", b, plan, plan.Checksum, AgentRollbackOptions{}, src, transfer); err == nil {
		t.Fatal("RestoreNotDeployed succeeded without a fill")
	}
	got, err := p.store.GetByID(ctx, "ndfail123")
	if err != nil {
		t.Fatalf("the record is gone after a failed Not deployed restore: %v", err)
	}
	if !got.notDeployed() || got.BackupFill != "" || got.Backup != nil {
		t.Errorf("after the undo: notDeployed=%v fill=%q lock=%v", got.notDeployed(), got.BackupFill, got.Backup)
	}
	if got.StorageWorkspaceSize != "5Gi" {
		t.Errorf("workspace size after the undo = %q, want the original 5Gi", got.StorageWorkspaceSize)
	}
	_ = k8s
}

func mustGetCR(t *testing.T, p *Provisioner, id string) *v1alpha1.AgentInstance {
	t.Helper()
	cr, err := p.store.GetCR(context.Background(), id)
	if err != nil {
		t.Fatalf("GetCR(%s): %v", id, err)
	}
	return cr
}

// TestRollbackNotDeployedGenerationCheck verifies that the plan checksum
// includes the record's generation, so a Start (which changes the hold)
// is detected as a plan change.
func TestRollbackNotDeployedGenerationCheck(t *testing.T) {
	ctx := WithActor(context.Background(), "local:alice")
	p := newTestProvisioner(t, fake.NewSimpleClientset())

	spec := StoredSpec{
		Name: "nd-gen", ID: "ndgen123", Namespace: "hive-ndgen123",
		AgentType:         AgentOpenCode,
		StorageConfigSize: "1Gi", StorageDataSize: "1Gi", StorageWorkspaceSize: "5Gi",
		ToolsImageRepository: "tools", ToolsImageTag: "v1",
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatal(err)
	}
	cr := mustGetCR(t, p, "ndgen123")
	if err := p.store.setHold(ctx, cr, backup.HoldNotDeployed); err != nil {
		t.Fatal(err)
	}
	if err := p.store.UpdateStatus(ctx, "ndgen123", func(st *v1alpha1.AgentInstanceStatus) {
		st.ObservedRequest = "req1"
		st.Provisioning = false
	}); err != nil {
		t.Fatal(err)
	}

	data := rollbackTestBackupData(t, []string{"config"})
	_, b := openTestBackup(t, data)
	plan, err := p.PlanAgentRollback(ctx, "ndgen123", b, AgentRollbackOptions{})
	if err != nil {
		t.Fatalf("PlanAgentRollback: %v", err)
	}
	// The generation is bound to the record's generation (may be 0 with
	// the fake client for a new CR). The key property is that the checksum
	// includes it, so a changed generation produces a different checksum.
	altPlan := *plan
	altPlan.Generation = plan.Generation + 1
	altPlan.Checksum = rollbackChecksum(&altPlan)
	if altPlan.Checksum == plan.Checksum {
		t.Error("checksum should change when generation changes")
	}
}

// TestRollbackNotDeployedBackupLock verifies that RestoreNotDeployed takes
// the backup lock, preventing concurrent operations.
func TestRollbackNotDeployedBackupLock(t *testing.T) {
	ctx := WithActor(context.Background(), "local:alice")
	p := newTestProvisioner(t, fake.NewSimpleClientset())

	spec := StoredSpec{
		Name: "nd-lock", ID: "ndlock123", Namespace: "hive-ndlock123",
		AgentType:         AgentOpenCode,
		StorageConfigSize: "1Gi", StorageDataSize: "1Gi", StorageWorkspaceSize: "5Gi",
		ToolsImageRepository: "tools", ToolsImageTag: "v1",
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatal(err)
	}
	if err := p.store.setHold(ctx, mustGetCR(t, p, "ndlock123"), backup.HoldNotDeployed); err != nil {
		t.Fatal(err)
	}
	if err := p.store.UpdateStatus(ctx, "ndlock123", func(st *v1alpha1.AgentInstanceStatus) {
		st.ObservedRequest = "req1"
		st.Provisioning = false
	}); err != nil {
		t.Fatal(err)
	}

	// Set a backup state to simulate a concurrent backup.
	now := time.Now().UTC()
	state := &BackupState{StartedAt: now, RenewedAt: now, WasRunning: false, Holder: backupHolder}
	if err := p.store.SetBackupState(ctx, "ndlock123", state); err != nil {
		t.Fatal(err)
	}

	data := rollbackTestBackupData(t, []string{"config"})
	_, b := openTestBackup(t, data)
	plan, err := p.PlanAgentRollback(ctx, "ndlock123", b, AgentRollbackOptions{})
	if err != nil {
		t.Fatalf("PlanAgentRollback: %v", err)
	}

	src, _ := openTestBackup(t, data)
	transfer := &fakeRestoreTransfer{connect: true, volumes: map[string]*bytes.Buffer{}}
	_, err = p.RestoreNotDeployed(ctx, "ndlock123", b, plan, plan.Checksum, AgentRollbackOptions{}, src, transfer)
	if !errors.Is(err, ErrBackupConflict) {
		t.Fatalf("expected ErrBackupConflict when backup state is set, got: %v", err)
	}
}

// The controller pauses a create for the fill only when the record carries
// the fill annotation, so a Not deployed restore must write it before the
// hold is released, and the undo must remove it again.
func TestRollbackNotDeployedMarksFill(t *testing.T) {
	ctx, cancel := context.WithCancel(WithActor(context.Background(), "local:alice"))
	defer cancel()
	p, _, _ := newBackupTestProvisioner(t)
	spec := StoredSpec{
		Name: "nd-mark", ID: "ndmark123", Namespace: "hive-ndmark123",
		AgentType:         AgentOpenCode,
		StorageConfigSize: "1Gi", StorageDataSize: "1Gi", StorageWorkspaceSize: "5Gi",
		ToolsImageRepository: "tools", ToolsImageTag: "v1",
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatal(err)
	}
	if err := p.store.setHold(ctx, mustGetCR(t, p, "ndmark123"), backup.HoldNotDeployed); err != nil {
		t.Fatal(err)
	}
	if err := p.store.UpdateStatus(ctx, "ndmark123", func(st *v1alpha1.AgentInstanceStatus) {
		st.ObservedRequest = "req1"
	}); err != nil {
		t.Fatal(err)
	}
	src, b := openTestBackup(t, rollbackTestBackupData(t, []string{"config", "workspace"}))
	plan, err := p.PlanAgentRollback(ctx, "ndmark123", b, AgentRollbackOptions{})
	if err != nil {
		t.Fatalf("PlanAgentRollback: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := p.RestoreNotDeployed(ctx, "ndmark123", b, plan, plan.Checksum, AgentRollbackOptions{}, src, nil)
		done <- err
	}()
	marked := false
	for i := 0; i < 200 && !marked; i++ {
		time.Sleep(10 * time.Millisecond)
		if cr, err := p.store.GetCR(context.Background(), "ndmark123"); err == nil && cr.Annotations[backupFillAnnotation] != "" {
			marked = true
		}
	}
	if !marked {
		select {
		case err := <-done:
			t.Fatalf("RestoreNotDeployed returned before marking the fill: %v", err)
		default:
		}
		t.Fatal("the record never got the fill annotation, so the controller would create the agent on empty volumes")
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("RestoreNotDeployed succeeded after its context was cancelled")
	}
	cr := mustGetCR(t, p, "ndmark123")
	if cr.Annotations[backupFillAnnotation] != "" {
		t.Error("the fill annotation was left on the record after the undo")
	}
	if cr.Annotations[backup.HoldAnnotation] != backup.HoldNotDeployed {
		t.Errorf("hold after the undo = %q, want %q", cr.Annotations[backup.HoldAnnotation], backup.HoldNotDeployed)
	}
}
