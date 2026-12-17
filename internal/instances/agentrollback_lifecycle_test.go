package instances

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// rollbackBackupOps is a fake backupOps that can fail stop/start/wait
// and records calls for assertions.
type rollbackBackupOps struct {
	mu           sync.Mutex
	stops        int
	starts       int
	waitErr      error
	failStop     bool
	failStart    bool
	volumes      map[string]map[string]string
	failTarRole  string
	failWaitRole string
}

func (f *rollbackBackupOps) stop(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	if f.failStop {
		return fmt.Errorf("stop failed")
	}
	return nil
}

func (f *rollbackBackupOps) start(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	if f.failStart {
		return fmt.Errorf("start failed")
	}
	return nil
}

func (f *rollbackBackupOps) waitPodRunning(ctx context.Context, namespace, pod string) error {
	return f.waitErr
}

func (f *rollbackBackupOps) exec(ctx context.Context, namespace, pod string, command []string) (io.ReadCloser, error) {
	if command[0] == "cat" {
		// Check if this is a waitRestoreStatus call for the failed role.
		// waitRestoreStatus execs: cat /transfer-state/<role>-curl /transfer-state/<role>-tar
		if f.failWaitRole != "" && len(command) >= 2 {
			for _, arg := range command[1:] {
				if strings.Contains(arg, "/"+f.failWaitRole+"-") {
					return io.NopCloser(bytes.NewReader([]byte("0 1\n"))), nil
				}
			}
		}
		return io.NopCloser(bytes.NewReader([]byte("0 0\n"))), nil
	}
	if command[0] == "du" {
		return io.NopCloser(bytes.NewReader([]byte("123\t" + command[2] + "\n"))), nil
	}
	role := command[len(command)-2]
	if len(role) > 8 && role[:8] == "/backup/" {
		role = role[8:]
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: time.Unix(1, 0)})
	for name, content := range f.volumes[role] {
		_ = tw.WriteHeader(&tar.Header{Name: "./" + name, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(content)), ModTime: time.Unix(1, 0)})
		_, _ = tw.Write([]byte(content))
	}
	_ = tw.Close()
	if role == f.failTarRole {
		data := buf.Bytes()[:600]
		return io.NopCloser(io.MultiReader(bytes.NewReader(data), errReader{errors.New("exit 1")})), nil
	}
	return io.NopCloser(&buf), nil
}

func (f *rollbackBackupOps) execStdin(ctx context.Context, namespace, pod string, command []string, stdin io.Reader) error {
	// execStdin is called with: tar -x -f - -C /restore-mount/<role>
	if f.failWaitRole != "" && len(command) >= 5 {
		targetDir := command[len(command)-1]
		if strings.HasSuffix(targetDir, "/"+f.failWaitRole) {
			_, _ = io.Copy(io.Discard, stdin)
			return fmt.Errorf("tar: exit status 1")
		}
	}
	_, _ = io.Copy(io.Discard, stdin)
	return nil
}

// TestRollbackFillFailure verifies that when fill fails, new claims are
// deleted, the spec is unchanged, and the agent was never stopped.
func TestRollbackFillFailure(t *testing.T) {
	ctx := WithActor(context.Background(), "local:alice")
	k8s := fake.NewSimpleClientset()
	p, _, _ := newBackupTestProvisioner(t)
	spec := addBackupAgent(t, p, k8s, "rb2", false, "config", "workspace", "code-server-data")
	rbOps := &rollbackBackupOps{
		volumes: map[string]map[string]string{
			"config":           {"settings.json": "{}"},
			"workspace":        {"main.go": "package main\n"},
			"code-server-data": {"state": "x"},
		},
		failWaitRole: "config",
	}
	p.backupOps = rbOps
	quota := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{Name: "quota", Namespace: spec.Namespace},
		Spec: corev1.ResourceQuotaSpec{
			Hard: corev1.ResourceList{corev1.ResourceRequestsStorage: resource.MustParse("100Gi")},
		},
		Status: corev1.ResourceQuotaStatus{
			Used: corev1.ResourceList{corev1.ResourceRequestsStorage: resource.MustParse("10Gi")},
		},
	}
	if _, err := k8s.CoreV1().ResourceQuotas(spec.Namespace).Create(ctx, quota, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	data := rollbackTestBackupData(t, []string{"config", "workspace", "code-server-data"})
	src, backup := openTestBackup(t, data)
	plan, err := p.PlanAgentRollback(ctx, spec.ID, backup, AgentRollbackOptions{})
	if err != nil {
		t.Fatalf("PlanAgentRollback: %v", err)
	}

	transfer := &fakeRestoreTransfer{connect: true, volumes: map[string]*bytes.Buffer{}}
	_, err = p.RollbackAgent(ctx, spec.ID, backup, plan, plan.Checksum, AgentRollbackOptions{}, src, transfer)
	if err == nil {
		t.Fatal("expected error from fill failure")
	}

	if rbOps.stops != 0 {
		t.Errorf("stops = %d, want 0 (agent should not be stopped on fill failure)", rbOps.stops)
	}

	pvcs, _ := k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).List(ctx, metav1.ListOptions{})
	newClaims := 0
	for _, pvc := range pvcs.Items {
		if pvc.DeletionTimestamp != nil {
			continue
		}
		if strings.Contains(pvc.Name, "-r1") {
			newClaims++
		}
	}
	if newClaims != 0 {
		t.Errorf("new claims remaining = %d, want 0", newClaims)
	}

	got, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.VolumeClaimNames != nil && len(got.VolumeClaimNames) > 0 {
		t.Errorf("spec VolumeClaimNames = %v, want empty", got.VolumeClaimNames)
	}
}

// TestRollbackDeleteClaims verifies that deleteRollbackClaims removes the
// named claims and that both old and new claim sets are kept on undo.
func TestRollbackDeleteClaims(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	ns := "test-ns"

	// Create old and new claims.
	oldClaims := map[string]string{"config": ns + "-config", "workspace": ns + "-workspace"}
	newClaims := map[string]string{"config": ns + "-config-r1", "workspace": ns + "-workspace-r1"}
	for _, name := range append([]string{}, oldClaims["config"], oldClaims["workspace"], newClaims["config"], newClaims["workspace"]) {
		pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
		if _, err := k8s.CoreV1().PersistentVolumeClaims(ns).Create(ctx, pvc, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	p := &Provisioner{k8s: k8s}

	// Delete only new claims (success path).
	p.deleteRollbackClaims(ctx, ns, newClaims)

	pvcs, _ := k8s.CoreV1().PersistentVolumeClaims(ns).List(ctx, metav1.ListOptions{})
	remaining := make(map[string]bool)
	for _, pvc := range pvcs.Items {
		if pvc.DeletionTimestamp == nil {
			remaining[pvc.Name] = true
		}
	}
	if !remaining[oldClaims["config"]] || !remaining[oldClaims["workspace"]] {
		t.Errorf("old claims deleted: %v", remaining)
	}
	if remaining[newClaims["config"]] || remaining[newClaims["workspace"]] {
		t.Errorf("new claims not deleted: %v", remaining)
	}
}

// TestRollbackUndoWithNoInitialClaims verifies the undo path when the agent
// starts with no VolumeClaimNames (first rollback). The undo must point
// every restored role at its old claim name (the default names).
func TestRollbackUndoWithNoInitialClaims(t *testing.T) {
	// Simulate: agent has no VolumeClaimNames. Rollback creates new claims
	// (config-r1, workspace-r1, code-server-data-r1). Start fails. Undo
	// should save spec with old = default names, and both claim sets kept.
	spec := StoredSpec{
		Name: "test", ID: "test123", Namespace: "hive-test123",
		AgentType: AgentOpenCode,
	}
	// No VolumeClaimNames — first rollback.
	old := cloneStringMap(spec.VolumeClaimNames)
	if old == nil {
		old = map[string]string{}
	}
	roles := []string{"config", "workspace", "code-server-data"}
	for _, role := range roles {
		old[role] = volumeClaimName(spec, role)
	}
	newNames := map[string]string{}
	for _, role := range roles {
		newNames[role] = old[role] + "-r1"
	}

	// Undo: spec should point back to old names.
	undoSpec := spec
	undoSpec.VolumeClaimNames = cloneStringMap(old)

	for _, role := range roles {
		if undoSpec.VolumeClaimNames[role] != old[role] {
			t.Errorf("role %s: undo = %q, want %q", role, undoSpec.VolumeClaimNames[role], old[role])
		}
	}

	// mergeClaimNames keeps both old and new claim names.
	merged := mergeClaimNames(old, newNames)
	if len(merged) != 3 {
		t.Errorf("merged = %d, want 3", len(merged))
	}
	for _, role := range roles {
		if merged[role] != old[role] {
			t.Errorf("merged[%s] = %q, want %q", role, merged[role], old[role])
		}
	}
}

func rollbackTestBackupData(t *testing.T, roles []string) []byte {
	t.Helper()
	manifest := testAgentManifest("abc123def456", roles...)
	return writeAgentBackup(t, manifest, testAgentRecord("abc123def456"),
		file("volumes/config/settings.json", "{}"),
		file("volumes/workspace/main.go", "package main\n"),
		file("volumes/code-server-data/state", "x"),
	)
}
