package instances

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/backup/archive"
)

const testBackupPassphrase = "a sufficiently long passphrase"

func TestAgentBackupIncludesDataVolumeForRetainedHomeFolders(t *testing.T) {
	for _, role := range BackupVolumeRoles {
		if role == "data" {
			return
		}
	}
	t.Fatal("agent backup omits the data volume that stores retained home folders")
}

// fakeBackupOps serves du and tar from in-memory volumes.
type fakeBackupOps struct {
	mu       sync.Mutex
	stops    int
	starts   int
	volumes  map[string]map[string]string
	failRole string
	hangRole string
	tarRC    string // what `cat /transfer-state/tar-rc` prints; "0" when empty
	onExec   func(command []string)
	// stdinRuns records execStdin calls: the command and what it read.
	stdinRuns []stdinRun
}

type stdinRun struct {
	command []string
	input   []byte
}

func (f *fakeBackupOps) execStdin(_ context.Context, _, _ string, command []string, stdin io.Reader) error {
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stdinRuns = append(f.stdinRuns, stdinRun{command: command, input: raw})
	return nil
}

func (f *fakeBackupOps) stop(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	return nil
}

func (f *fakeBackupOps) start(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	return nil
}

func (f *fakeBackupOps) waitPodRunning(context.Context, string, string) error { return nil }

func (f *fakeBackupOps) exec(ctx context.Context, _, _ string, command []string) (io.ReadCloser, error) {
	if f.onExec != nil {
		f.onExec(command)
	}
	if command[0] == "cat" {
		rc := f.tarRC
		if rc == "" {
			rc = "0"
		}
		return io.NopCloser(strings.NewReader(rc + "\n")), nil
	}
	if command[0] == "du" {
		return io.NopCloser(strings.NewReader("123\t" + command[2] + "\n")), nil
	}
	role := strings.TrimPrefix(command[len(command)-2], "/backup/")
	if role == f.hangRole {
		pr, pw := io.Pipe()
		go func() {
			<-ctx.Done()
			_ = pw.CloseWithError(ctx.Err())
		}()
		return pr, nil
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: time.Unix(1, 0)})
	for _, name := range sortedKeys(f.volumes[role]) {
		content := f.volumes[role][name]
		_ = tw.WriteHeader(&tar.Header{Name: "./" + name, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(content)), ModTime: time.Unix(1, 0)})
		_, _ = tw.Write([]byte(content))
	}
	_ = tw.Close()
	if role == f.failRole {
		data := buf.Bytes()[:600]
		return io.NopCloser(io.MultiReader(bytes.NewReader(data), errReader{errors.New("command terminated with exit code 1")})), nil
	}
	return io.NopCloser(&buf), nil
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func newBackupTestProvisioner(t *testing.T) (*Provisioner, *fake.Clientset, *fakeBackupOps) {
	t.Helper()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)
	ops := &fakeBackupOps{volumes: map[string]map[string]string{
		"config":           {"settings.json": "{}"},
		"workspace":        {"main.go": "package main\n"},
		"code-server-data": {"state": "x"},
	}}
	p.backupOps = ops
	return p, k8s, ops
}

// addBackupAgent stores a settled agent with the given volume roles.
func addBackupAgent(t *testing.T, p *Provisioner, k8s *fake.Clientset, id string, stopped bool, roles ...string) StoredSpec {
	t.Helper()
	ctx := context.Background()
	spec := StoredSpec{
		Name: "agent-" + id, ID: id, Namespace: "hive-" + id,
		AgentType: AgentOpenCode, Stopped: stopped, IngressHost: id + ".apps.example.test", IngressAuth: "agenthive",
		ToolsImageRepository: "tools", ToolsImageTag: "v1",
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if err := p.store.UpdateStatus(ctx, id, func(st *v1alpha1.AgentInstanceStatus) {
		st.ObservedRequest = "req1"
		st.Provisioning = false
	}); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}
	for _, role := range roles {
		name := volumeClaimName(spec, role)
		pvc := &corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: spec.Namespace},
			Spec: corev1.PersistentVolumeClaimSpec{Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
			}},
		}
		if _, err := k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Create(ctx, pvc, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	return spec
}

func readBackup(t *testing.T, data []byte) (archive.Manifest, []string, map[string][]byte) {
	t.Helper()
	r, err := archive.NewReader(bytes.NewReader(data), testBackupPassphrase)
	if err != nil {
		t.Fatalf("NewReader: %v", err)
	}
	var names []string
	contents := map[string][]byte{}
	for {
		hdr, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		body, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, hdr.Name)
		contents[hdr.Name] = body
	}
	return r.Manifest(), names, contents
}

func assertBackupFinished(t *testing.T, p *Provisioner, k8s *fake.Clientset, spec StoredSpec) {
	t.Helper()
	got, err := p.store.GetByID(context.Background(), spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Backup != nil {
		t.Errorf("backup annotation still set: %+v", got.Backup)
	}
	pods, err := k8s.CoreV1().Pods(spec.Namespace).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(pods.Items) != 0 {
		t.Errorf("helper pods left: %d", len(pods.Items))
	}
}

func TestStreamBackupWritesArchive(t *testing.T) {
	ctx := context.Background()
	p, k8s, ops := newBackupTestProvisioner(t)
	spec := addBackupAgent(t, p, k8s, "abc123", true, "config", "workspace")
	csd := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace + "-code-server-data", Namespace: spec.Namespace}}
	if _, err := k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Create(ctx, csd, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	plan, err := p.PlanBackup(ctx, spec.ID, nil)
	if err != nil {
		t.Fatalf("PlanBackup: %v", err)
	}
	var out bytes.Buffer
	if err := p.StreamBackup(ctx, plan, testBackupPassphrase, "v9.9.9", &out, nil); err != nil {
		t.Fatalf("StreamBackup: %v", err)
	}

	manifest, names, contents := readBackup(t, out.Bytes())
	if manifest.Kind != archive.KindAgent || manifest.AgentHiveVersion != "v9.9.9" {
		t.Errorf("manifest = %+v", manifest)
	}
	if manifest.Agent == nil || manifest.Agent.ID != spec.ID || manifest.Agent.Name != spec.Name || manifest.Agent.AgentType != "opencode" {
		t.Errorf("manifest agent = %+v", manifest.Agent)
	}
	if len(manifest.LeftOut) != 0 {
		t.Errorf("leftOut = %v, want none", manifest.LeftOut)
	}
	for _, role := range []string{"config", "workspace", "code-server-data"} {
		if info, ok := manifest.Volumes[role]; !ok || info.UsedBytes != 123*1024 {
			t.Errorf("volume %s = %+v (present %v)", role, info, ok)
		}
	}
	want := []string{
		"objects/AgentInstance/abc123.json",
		"volumes/config/settings.json",
		"volumes/workspace/main.go",
		"volumes/code-server-data/state",
	}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("entries = %v, want %v", names, want)
	}
	if string(contents["volumes/workspace/main.go"]) != "package main\n" {
		t.Errorf("workspace file = %q", contents["volumes/workspace/main.go"])
	}
	var record map[string]interface{}
	if err := json.Unmarshal(contents["objects/AgentInstance/abc123.json"], &record); err != nil {
		t.Fatal(err)
	}
	if _, ok := record["status"]; ok {
		t.Error("record keeps its status")
	}
	metadata := record["metadata"].(map[string]interface{})
	for _, field := range []string{"uid", "resourceVersion", "creationTimestamp", "managedFields", "finalizers", "namespace"} {
		if _, ok := metadata[field]; ok {
			t.Errorf("record keeps metadata.%s", field)
		}
	}
	if annotations, ok := metadata["annotations"].(map[string]interface{}); ok {
		if _, ok := annotations[requestAnnotation]; ok {
			t.Error("record keeps the request annotation")
		}
		if _, ok := annotations[backupAnnotation]; ok {
			t.Error("record keeps the backup annotation")
		}
	}
	recordSpec := record["spec"].(map[string]interface{})
	if _, ok := recordSpec["ingressHost"]; ok {
		t.Error("record keeps the agent's URL")
	}
	if recordSpec["ingressAuth"] != "agenthive" {
		t.Errorf("record ingressAuth = %v, want agenthive", recordSpec["ingressAuth"])
	}
	if recordSpec["id"] != spec.ID {
		t.Errorf("record spec id = %v", recordSpec["id"])
	}
	if ops.stops != 0 || ops.starts != 0 {
		t.Errorf("stopped agent: stops=%d starts=%d, want 0/0", ops.stops, ops.starts)
	}
	assertBackupFinished(t, p, k8s, spec)
}

func TestStreamBackupStopsAndStartsRunningAgent(t *testing.T) {
	ctx := context.Background()
	p, k8s, ops := newBackupTestProvisioner(t)
	spec := addBackupAgent(t, p, k8s, "run123", false, "config", "workspace")
	var during *StoredSpec
	ops.onExec = func(command []string) {
		if command[0] == "tar" && during == nil {
			during, _ = p.store.GetByID(ctx, spec.ID)
		}
	}

	plan, err := p.PlanBackup(ctx, spec.ID, []string{"workspace"})
	if err != nil {
		t.Fatalf("PlanBackup: %v", err)
	}
	if len(plan.LeftOut) != 1 || plan.LeftOut[0] != "config" {
		t.Errorf("leftOut = %v, want [config]", plan.LeftOut)
	}
	var out bytes.Buffer
	if err := p.StreamBackup(ctx, plan, testBackupPassphrase, "v1", &out, nil); err != nil {
		t.Fatalf("StreamBackup: %v", err)
	}
	if ops.stops != 1 || ops.starts != 1 {
		t.Errorf("stops=%d starts=%d, want 1/1", ops.stops, ops.starts)
	}
	if during == nil || during.Backup == nil || !during.Backup.WasRunning {
		t.Fatalf("annotation during the copy = %+v", during)
	}
	if phase, _ := phaseFor(*during, PhaseRunning, ""); phase != PhaseBackingUp {
		t.Errorf("phase during the copy = %s, want %s", phase, PhaseBackingUp)
	}
	manifest, names, _ := readBackup(t, out.Bytes())
	if len(manifest.LeftOut) != 1 || manifest.LeftOut[0] != "config" {
		t.Errorf("manifest leftOut = %v", manifest.LeftOut)
	}
	for _, name := range names {
		if strings.HasPrefix(name, "volumes/config/") {
			t.Errorf("left-out volume copied: %s", name)
		}
	}
	assertBackupFinished(t, p, k8s, spec)
}

func TestStreamBackupFailureStartsAgentAgain(t *testing.T) {
	ctx := context.Background()
	p, k8s, ops := newBackupTestProvisioner(t)
	ops.volumes["workspace"]["big"] = strings.Repeat("x", 4096)
	ops.failRole = "workspace"
	spec := addBackupAgent(t, p, k8s, "fail12", false, "config", "workspace")
	plan, err := p.PlanBackup(ctx, spec.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := p.StreamBackup(ctx, plan, testBackupPassphrase, "v1", &out, nil); err == nil {
		t.Fatal("StreamBackup succeeded on a failed tar")
	}
	if ops.starts != 1 {
		t.Errorf("starts = %d, want 1", ops.starts)
	}
	assertBackupFinished(t, p, k8s, spec)
	if r, err := archive.NewReader(bytes.NewReader(out.Bytes()), testBackupPassphrase); err == nil {
		for {
			_, err := r.Next()
			if err == io.EOF {
				t.Error("a cut-off backup reads as complete")
			}
			if err != nil {
				break
			}
		}
	}
}

func TestStreamBackupClientGoneStartsAgentAgain(t *testing.T) {
	p, k8s, ops := newBackupTestProvisioner(t)
	ops.hangRole = "workspace"
	spec := addBackupAgent(t, p, k8s, "gone12", false, "workspace")
	plan, err := p.PlanBackup(context.Background(), spec.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ops.onExec = func(command []string) {
		if command[0] == "tar" {
			go func() {
				time.Sleep(50 * time.Millisecond)
				cancel()
			}()
		}
	}
	if err := p.StreamBackup(ctx, plan, testBackupPassphrase, "v1", io.Discard, nil); err == nil {
		t.Fatal("StreamBackup succeeded after the client went away")
	}
	if ops.starts != 1 {
		t.Errorf("starts = %d, want 1", ops.starts)
	}
	assertBackupFinished(t, p, k8s, spec)
}

func TestPlanBackupRefusals(t *testing.T) {
	ctx := context.Background()
	p, k8s, _ := newBackupTestProvisioner(t)

	task := StoredSpec{Name: "task", ID: "task12", Namespace: "hive-task12", AgentType: AgentOpenCode, Mode: "task"}
	if err := p.store.Reserve(ctx, task, "req1"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.PlanBackup(ctx, task.ID, nil); !errors.Is(err, ErrBackupTaskMode) {
		t.Errorf("task agent: err = %v, want ErrBackupTaskMode", err)
	}

	busy := addBackupAgent(t, p, k8s, "busy12", false, "workspace")
	if err := p.store.UpdateStatus(ctx, busy.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Tasks = []v1alpha1.AgentTaskRecord{{ID: "t1", Status: "Running"}}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.PlanBackup(ctx, busy.ID, nil); !errors.Is(err, ErrBackupConflict) || !strings.Contains(err.Error(), "task") {
		t.Errorf("running task: err = %v, want ErrBackupConflict about the task", err)
	}

	pending := addBackupAgent(t, p, k8s, "pend12", false, "workspace")
	if err := p.store.RequestUpdate(ctx, pending.ID, "req2"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.PlanBackup(ctx, pending.ID, nil); !errors.Is(err, ErrBackupConflict) {
		t.Errorf("change pending: err = %v, want ErrBackupConflict", err)
	}

	agent := addBackupAgent(t, p, k8s, "ok1234", false, "config", "workspace")
	if _, err := p.PlanBackup(ctx, agent.ID, []string{"data"}); !errors.Is(err, ErrBackupVolume) {
		t.Errorf("absent volume: err = %v, want ErrBackupVolume", err)
	}
	if _, err := p.PlanBackup(ctx, agent.ID, []string{}); !errors.Is(err, ErrBackupVolume) {
		t.Errorf("no volume: err = %v, want ErrBackupVolume", err)
	}
	if _, err := p.PlanBackup(ctx, "nope12", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing agent: err = %v, want ErrNotFound", err)
	}

	now := time.Now().UTC()
	if err := p.store.SetBackupState(ctx, agent.ID, &BackupState{StartedAt: now, RenewedAt: now, Holder: "other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.PlanBackup(ctx, agent.ID, nil); !errors.Is(err, ErrBackupConflict) {
		t.Errorf("backup running: err = %v, want ErrBackupConflict", err)
	}

	// The fleet-wide limit: agent's backup plus one more is two.
	other := addBackupAgent(t, p, k8s, "oth123", false, "workspace")
	if err := p.store.SetBackupState(ctx, other.ID, &BackupState{StartedAt: now, RenewedAt: now, Holder: "other"}); err != nil {
		t.Fatal(err)
	}
	third := addBackupAgent(t, p, k8s, "thr123", false, "workspace")
	if _, err := p.PlanBackup(ctx, third.ID, nil); !errors.Is(err, ErrBackupLimit) {
		t.Errorf("fleet limit: err = %v, want ErrBackupLimit", err)
	}
	// A stale annotation doesn't count against the limit.
	old := now.Add(-time.Hour)
	if err := p.store.SetBackupState(ctx, other.ID, &BackupState{StartedAt: old, RenewedAt: old, Holder: "other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.PlanBackup(ctx, third.ID, nil); err != nil {
		t.Errorf("stale backup counted against the limit: %v", err)
	}
}

func TestSweepBackups(t *testing.T) {
	ctx := context.Background()
	p, k8s, ops := newBackupTestProvisioner(t)
	now := time.Now().UTC()
	old := now.Add(-time.Hour)

	stale := addBackupAgent(t, p, k8s, "stale1", true, "workspace")
	if err := p.store.SetBackupState(ctx, stale.ID, &BackupState{StartedAt: old, RenewedAt: old, WasRunning: true, Holder: backupHolder}); err != nil {
		t.Fatal(err)
	}
	leftover := backupHelperPod(stale, stale.Namespace+"-backup-aaaaaa", []BackupVolume{{Role: "workspace", ClaimName: "w"}})
	if _, err := k8s.CoreV1().Pods(stale.Namespace).Create(ctx, leftover, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	fresh := addBackupAgent(t, p, k8s, "fresh1", true, "workspace")
	if err := p.store.SetBackupState(ctx, fresh.ID, &BackupState{StartedAt: now, RenewedAt: now, WasRunning: false, Holder: "previous"}); err != nil {
		t.Fatal(err)
	}

	p.SweepBackups(ctx, false)
	if ops.starts != 1 {
		t.Errorf("starts after the sweep = %d, want 1 (the stale backup's agent)", ops.starts)
	}
	got, _ := p.store.GetByID(ctx, stale.ID)
	if got.Backup != nil {
		t.Error("stale annotation not removed")
	}
	got, _ = p.store.GetByID(ctx, fresh.ID)
	if got.Backup == nil {
		t.Error("a fresh backup of another process was finished by a periodic sweep")
	}

	// At startup, an annotation of an earlier process has no stream left.
	p.SweepBackups(ctx, true)
	got, _ = p.store.GetByID(ctx, fresh.ID)
	if got.Backup != nil {
		t.Error("startup sweep left an earlier process's backup")
	}
	if ops.starts != 1 {
		t.Errorf("starts = %d: an agent that was stopped before the backup was started", ops.starts)
	}
}

func TestBackupHelperPod(t *testing.T) {
	spec := StoredSpec{ID: "abc123", Namespace: "hive-abc123", ToolsImageRepository: "tools", ToolsImageTag: "v1"}
	pod := backupHelperPod(spec, "hive-abc123-backup-aaaaaa", []BackupVolume{
		{Role: "config", ClaimName: "hive-abc123-config"},
		{Role: "workspace", ClaimName: "hive-abc123-workspace"},
	})
	if pod.Labels[transferLabel] != "true" {
		t.Errorf("labels = %v", pod.Labels)
	}
	sc := pod.Spec.SecurityContext
	if sc == nil || sc.RunAsUser == nil || *sc.RunAsUser != 1000 || sc.FSGroup == nil || *sc.FSGroup != 1000 || sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot {
		t.Errorf("pod security context = %+v", sc)
	}
	if sc.FSGroupChangePolicy == nil || *sc.FSGroupChangePolicy != corev1.FSGroupChangeOnRootMismatch {
		t.Error("fsGroup change policy must be OnRootMismatch, so a large volume isn't chowned")
	}
	if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken {
		t.Error("service account token mounted")
	}
	container := pod.Spec.Containers[0]
	if container.Name != backupContainer || container.Image != "tools:v1" {
		t.Errorf("container = %s %s", container.Name, container.Image)
	}
	if len(container.VolumeMounts) != 2 || len(pod.Spec.Volumes) != 2 {
		t.Fatalf("mounts = %v volumes = %v", container.VolumeMounts, pod.Spec.Volumes)
	}
	for i, mount := range container.VolumeMounts {
		if !mount.ReadOnly || !pod.Spec.Volumes[i].PersistentVolumeClaim.ReadOnly {
			t.Errorf("volume %s is not read-only", mount.Name)
		}
		if mount.MountPath != "/backup/"+mount.Name {
			t.Errorf("mount path = %s", mount.MountPath)
		}
	}
}
