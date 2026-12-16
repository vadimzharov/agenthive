package instances

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/agenthivetls"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// fakeTransfer stands in for the API's transfer and the helper pod's upload.
type fakeTransfer struct {
	r           *io.PipeReader
	w           *io.PipeWriter
	connected   chan struct{}
	once        sync.Once
	invalidated atomic.Bool
}

func newFakeTransfer() *fakeTransfer {
	r, w := io.Pipe()
	return &fakeTransfer{r: r, w: w, connected: make(chan struct{})}
}

func (f *fakeTransfer) ID() string                 { return "transfer123" }
func (f *fakeTransfer) Token() string              { return "token-not-for-logs" }
func (f *fakeTransfer) Connected() <-chan struct{} { return f.connected }
func (f *fakeTransfer) Reader() io.Reader          { return f.r }
func (f *fakeTransfer) Invalidate() {
	f.invalidated.Store(true)
	_ = f.r.CloseWithError(io.ErrClosedPipe)
}

// upload sends what `tar -c -C /backup <roles>` would, plus tar's padding.
func (f *fakeTransfer) upload(volumes map[string]map[string]string) {
	f.once.Do(func() { close(f.connected) })
	tw := tar.NewWriter(f.w)
	for _, role := range sortedKeys(volumes) {
		_ = tw.WriteHeader(&tar.Header{Name: role + "/", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: time.Unix(1, 0)})
		for _, name := range sortedKeys(volumes[role]) {
			content := volumes[role][name]
			_ = tw.WriteHeader(&tar.Header{Name: role + "/" + name, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(content)), ModTime: time.Unix(1, 0)})
			_, _ = tw.Write([]byte(content))
		}
	}
	_ = tw.Close()
	_, _ = f.w.Write(make([]byte, 8192))
	_ = f.w.Close()
}

func withInternalTLS(p *Provisioner) {
	p.internalTLS = &agenthivetls.Controller{Enabled: true, Service: "agenthive", Namespace: "agenthive-system"}
}

// directObjects records what the helper pod sees while the backup runs.
type directObjects struct {
	pod      *corev1.Pod
	secret   *corev1.Secret
	policies int
	state    BackupState
}

func observeOnExec(t *testing.T, p *Provisioner, k8s *fake.Clientset, ops *fakeBackupOps, spec StoredSpec, when string, seen *directObjects) {
	ops.onExec = func(command []string) {
		if command[0] != when {
			return
		}
		ctx := context.Background()
		if pods, _ := k8s.CoreV1().Pods(spec.Namespace).List(ctx, metav1.ListOptions{}); len(pods.Items) == 1 {
			seen.pod = pods.Items[0].DeepCopy()
			seen.secret, _ = k8s.CoreV1().Secrets(spec.Namespace).Get(ctx, transferSecretName(seen.pod.Name), metav1.GetOptions{})
		}
		if nps, _ := k8s.NetworkingV1().NetworkPolicies(spec.Namespace).List(ctx, metav1.ListOptions{}); nps != nil {
			seen.policies = len(nps.Items)
		}
		if got, err := p.store.GetByID(ctx, spec.ID); err == nil && got.Backup != nil {
			seen.state = *got.Backup
		}
	}
}

func TestStreamBackupDirectTransfer(t *testing.T) {
	ctx := context.Background()
	p, k8s, ops := newBackupTestProvisioner(t)
	withInternalTLS(p)
	spec := addBackupAgent(t, p, k8s, "dir123", false, "config", "workspace")
	plan, err := p.PlanBackup(ctx, spec.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	transfer := newFakeTransfer()
	go transfer.upload(map[string]map[string]string{
		"config":    {"settings.json": "{}"},
		"workspace": {"main.go": "package main\n", "sub/x.txt": "x"},
	})
	var seen directObjects
	observeOnExec(t, p, k8s, ops, spec, "cat", &seen)
	var out bytes.Buffer
	if err := p.StreamBackup(ctx, plan, testBackupPassphrase, "v1", &out, transfer); err != nil {
		t.Fatalf("StreamBackup: %v", err)
	}
	_, names, contents := readBackup(t, out.Bytes())
	want := "objects/AgentInstance/dir123.json,volumes/config/settings.json,volumes/workspace/main.go,volumes/workspace/sub/x.txt"
	if strings.Join(names, ",") != want {
		t.Errorf("entries = %v", names)
	}
	if string(contents["volumes/workspace/sub/x.txt"]) != "x" {
		t.Errorf("file = %q", contents["volumes/workspace/sub/x.txt"])
	}
	if seen.state.Transfer != TransferDirect || seen.state.Message() != "backing up (direct connection)" {
		t.Errorf("state while copying = %+v", seen.state)
	}
	if seen.pod == nil {
		t.Fatal("no helper pod while copying")
	}
	command := strings.Join(seen.pod.Spec.Containers[0].Command, " ")
	if !strings.Contains(command, "https://agenthive.agenthive-system.svc/internal/transfers/transfer123 config workspace") {
		t.Errorf("helper command = %q", command)
	}
	if strings.Contains(command, transfer.Token()) {
		t.Error("the token is in the helper pod's command")
	}
	if seen.secret == nil || seen.secret.StringData["header"] != "Authorization: Bearer "+transfer.Token() {
		t.Errorf("transfer Secret = %+v", seen.secret)
	} else if len(seen.secret.OwnerReferences) != 1 || seen.secret.OwnerReferences[0].Name != seen.pod.Name {
		t.Errorf("transfer Secret owner = %+v", seen.secret.OwnerReferences)
	}
	if seen.policies != 1 {
		t.Errorf("transfer policies while copying = %d", seen.policies)
	}
	if ops.stops != 1 || ops.starts != 1 {
		t.Errorf("stops=%d starts=%d", ops.stops, ops.starts)
	}
	if nps, _ := k8s.NetworkingV1().NetworkPolicies(spec.Namespace).List(ctx, metav1.ListOptions{}); len(nps.Items) != 0 {
		t.Errorf("transfer policy left: %d", len(nps.Items))
	}
	if secrets, _ := k8s.CoreV1().Secrets(spec.Namespace).List(ctx, metav1.ListOptions{}); len(secrets.Items) != 0 {
		t.Errorf("transfer Secrets left: %d", len(secrets.Items))
	}
	if !transfer.invalidated.Load() {
		t.Error("transfer not invalidated at the end")
	}
	assertBackupFinished(t, p, k8s, spec)
}

func TestStreamBackupFallsBackWhenHelperDoesNotConnect(t *testing.T) {
	ctx := context.Background()
	p, k8s, ops := newBackupTestProvisioner(t)
	withInternalTLS(p)
	p.backupConnectWait = 50 * time.Millisecond
	spec := addBackupAgent(t, p, k8s, "fb1234", true, "config", "workspace")
	plan, err := p.PlanBackup(ctx, spec.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	transfer := newFakeTransfer()
	var seen directObjects
	observeOnExec(t, p, k8s, ops, spec, "tar", &seen)
	var out bytes.Buffer
	if err := p.StreamBackup(ctx, plan, testBackupPassphrase, "v1", &out, transfer); err != nil {
		t.Fatalf("StreamBackup: %v", err)
	}
	if !transfer.invalidated.Load() {
		t.Fatal("the transfer wasn't invalidated before the fallback")
	}
	if seen.state.Transfer != TransferExec || !strings.Contains(seen.state.Reason, "didn't connect within 50ms") {
		t.Errorf("state while copying = %+v", seen.state)
	}
	_, names, _ := readBackup(t, out.Bytes())
	if strings.Join(names, ",") != "objects/AgentInstance/fb1234.json,volumes/config/settings.json,volumes/workspace/main.go" {
		t.Errorf("entries = %v", names)
	}
	assertBackupFinished(t, p, k8s, spec)
}

func TestStreamBackupWithoutInternalTLSUsesExec(t *testing.T) {
	ctx := context.Background()
	p, k8s, ops := newBackupTestProvisioner(t)
	spec := addBackupAgent(t, p, k8s, "notls1", true, "config")
	plan, err := p.PlanBackup(ctx, spec.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	transfer := newFakeTransfer()
	var seen directObjects
	observeOnExec(t, p, k8s, ops, spec, "tar", &seen)
	var out bytes.Buffer
	if err := p.StreamBackup(ctx, plan, testBackupPassphrase, "v1", &out, transfer); err != nil {
		t.Fatalf("StreamBackup: %v", err)
	}
	if !transfer.invalidated.Load() {
		t.Error("transfer not invalidated")
	}
	if seen.state.Reason != "in-cluster HTTPS is turned off" || seen.policies != 0 {
		t.Errorf("state %+v, policies %d", seen.state, seen.policies)
	}
	if seen.pod != nil && seen.pod.Spec.Containers[0].Command[0] != "sleep" {
		t.Errorf("helper command = %v", seen.pod.Spec.Containers[0].Command)
	}
	assertBackupFinished(t, p, k8s, spec)
}

func TestStreamBackupDirectFailsWhenTarFailed(t *testing.T) {
	ctx := context.Background()
	p, k8s, ops := newBackupTestProvisioner(t)
	withInternalTLS(p)
	ops.tarRC = "1"
	spec := addBackupAgent(t, p, k8s, "tarbad", true, "config")
	plan, err := p.PlanBackup(ctx, spec.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	transfer := newFakeTransfer()
	go transfer.upload(map[string]map[string]string{"config": {"a": "b"}})
	err = p.StreamBackup(ctx, plan, testBackupPassphrase, "v1", io.Discard, transfer)
	if err == nil || !strings.Contains(err.Error(), "tar in the helper pod failed") {
		t.Fatalf("StreamBackup error = %v", err)
	}
	assertBackupFinished(t, p, k8s, spec)
}

func TestStreamBackupDirectRefusesUnplannedRole(t *testing.T) {
	ctx := context.Background()
	p, k8s, _ := newBackupTestProvisioner(t)
	withInternalTLS(p)
	spec := addBackupAgent(t, p, k8s, "badrol", true, "config")
	plan, err := p.PlanBackup(ctx, spec.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	transfer := newFakeTransfer()
	go transfer.upload(map[string]map[string]string{"config": {"a": "b"}, "secrets": {"x": "y"}})
	err = p.StreamBackup(ctx, plan, testBackupPassphrase, "v1", io.Discard, transfer)
	if err == nil || !strings.Contains(err.Error(), "unplanned volume role") {
		t.Fatalf("StreamBackup error = %v", err)
	}
	assertBackupFinished(t, p, k8s, spec)
}

func TestDirectTransferHelperPod(t *testing.T) {
	spec := StoredSpec{Name: "a", ID: "id1", Namespace: "hive-id1", ToolsImageRepository: "tools", ToolsImageTag: "v1"}
	volumes := []BackupVolume{{Role: "config", ClaimName: "c"}, {Role: "data", ClaimName: "d"}}
	pod := backupHelperPod(spec, "hive-id1-backup-x", volumes)
	useDirectTransfer(pod, "https://agenthive.ns.svc/internal/transfers/t1", volumes)
	c := pod.Spec.Containers[0]
	if c.Command[0] != "sh" || c.Command[1] != "-c" || c.Command[3] != "sh" || strings.Join(c.Command[4:], " ") != "https://agenthive.ns.svc/internal/transfers/t1 config data" {
		t.Errorf("command = %q", c.Command)
	}
	if pod.Labels[transferLabel] != "true" {
		t.Error("helper pod lacks the transfer label")
	}
	mounts := map[string]corev1.VolumeMount{}
	for _, m := range c.VolumeMounts {
		mounts[m.Name] = m
	}
	if !mounts["transfer-token"].ReadOnly || !mounts["agenthive-ca"].ReadOnly || !mounts["config"].ReadOnly || mounts["transfer-state"].ReadOnly {
		t.Errorf("mounts = %+v", c.VolumeMounts)
	}
	for _, v := range pod.Spec.Volumes {
		switch v.Name {
		case "transfer-token":
			if v.Secret == nil || v.Secret.SecretName != "hive-id1-backup-x-transfer" {
				t.Errorf("token volume = %+v", v)
			}
		case "agenthive-ca":
			if v.ConfigMap == nil || v.ConfigMap.Name != agenthivetls.CAConfigMapName || v.ConfigMap.Optional == nil || !*v.ConfigMap.Optional {
				t.Errorf("CA volume = %+v", v)
			}
		}
	}
}
