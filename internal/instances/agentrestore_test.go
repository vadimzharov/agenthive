package instances

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
	"github.com/vadimzharov/agenthive/internal/role"
)

// testEntry is one entry of a crafted agent backup.
type testEntry struct {
	name, body, link string
	typ              byte
	mode             int64
}

func file(name, body string) testEntry {
	return testEntry{name: name, body: body, typ: tar.TypeReg, mode: 0o644}
}
func dir(name string, mode int64) testEntry {
	return testEntry{name: name, typ: tar.TypeDir, mode: mode}
}
func symlink(name, target string) testEntry {
	return testEntry{name: name, link: target, typ: tar.TypeSymlink, mode: 0o777}
}
func hardlink(name, target string) testEntry {
	return testEntry{name: name, link: target, typ: tar.TypeLink, mode: 0o644}
}

func testAgentRecord(id string) map[string]any {
	return map[string]any{
		"apiVersion": "agenthive.io/v1alpha1", "kind": "AgentInstance",
		"metadata": map[string]any{"name": id},
		"spec": map[string]any{
			"name": "api-dev", "id": id, "agentType": "opencode", "owner": "local:alice",
			"storageConfigSize": "1Gi", "storageDataSize": "1Gi", "storageWorkspaceSize": "5Gi",
		},
	}
}

func testAgentManifest(id string, roles ...string) archive.Manifest {
	m := archive.Manifest{
		Kind: archive.KindAgent, AgentHiveVersion: "v0.9.0",
		Agent:   &archive.AgentRef{ID: id, Name: "api-dev", AgentType: "opencode"},
		Volumes: map[string]archive.VolumeInfo{},
	}
	for _, role := range roles {
		m.Volumes[role] = archive.VolumeInfo{UsedBytes: 4096, Size: "1Gi"}
	}
	return m
}

// writeAgentBackup writes a valid agent backup with archive.Writer, which
// checks names but not where links point.
func writeAgentBackup(t *testing.T, m archive.Manifest, record map[string]any, entries ...testEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := archive.NewWriter(&buf, testBackupPassphrase, m)
	if err != nil {
		t.Fatal(err)
	}
	if record != nil {
		if err := w.AddJSON(agentRecordPrefix+m.Agent.ID+".json", record); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Linkname: e.link, Size: int64(len(e.body)), ModTime: time.Unix(1700000000, 0)}
		if e.typ != tar.TypeReg {
			hdr.Size = 0
		}
		if err := w.AddFile(hdr, strings.NewReader(e.body)); err != nil {
			t.Fatalf("AddFile %s: %v", e.name, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// craftAgentBackup writes the layers by hand, so that names the writer
// refuses can be tested against the restore.
func craftAgentBackup(t *testing.T, m archive.Manifest, record map[string]any, entries ...testEntry) []byte {
	t.Helper()
	m.FormatVersion, m.DataVersion = archive.FormatVersion, archive.DataVersion
	var out bytes.Buffer
	recipient, err := age.NewScryptRecipient(testBackupPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	recipient.SetWorkFactor(10)
	enc, err := age.Encrypt(&out, recipient)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(enc)
	tw := tar.NewWriter(gz)
	add := func(hdr *tar.Header, body []byte) {
		hdr.Size = int64(len(body))
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(m)
	add(&tar.Header{Name: archive.ManifestName, Typeflag: tar.TypeReg, Mode: 0o600}, raw)
	raw, _ = json.Marshal(record)
	add(&tar.Header{Name: agentRecordPrefix + m.Agent.ID + ".json", Typeflag: tar.TypeReg, Mode: 0o600}, raw)
	for _, e := range entries {
		add(&tar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Linkname: e.link}, []byte(e.body))
	}
	for _, c := range []io.Closer{tw, gz, enc} {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return out.Bytes()
}

func openTestBackup(t *testing.T, data []byte) (*archive.Reader, *AgentBackup) {
	t.Helper()
	r, err := archive.NewReader(bytes.NewReader(data), testBackupPassphrase)
	if err != nil {
		t.Fatalf("NewReader: %v", err)
	}
	b, err := ReadAgentBackup(r)
	if err != nil {
		t.Fatalf("ReadAgentBackup: %v", err)
	}
	return r, b
}

type unpacked struct {
	typ     byte
	mode    int64
	link    string
	content string
}

func untar(t *testing.T, data []byte) map[string]unpacked {
	t.Helper()
	out := map[string]unpacked{}
	tr := tar.NewReader(bytes.NewReader(data))
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		out[hdr.Name] = unpacked{typ: hdr.Typeflag, mode: hdr.Mode, link: hdr.Linkname, content: string(body)}
	}
}

// restoreAll reads every volume as the restore does.
func restoreAll(t *testing.T, data []byte) (map[string]map[string]unpacked, map[string][]dirMode, error) {
	t.Helper()
	r, b := openTestBackup(t, data)
	var roles []string
	for role := range b.Manifest.Volumes {
		roles = append(roles, role)
	}
	e := newRestoreEntries(r, roles)
	volumes := map[string]map[string]unpacked{}
	modes := map[string][]dirMode{}
	for {
		role, err := e.nextVolume()
		if err != nil {
			return volumes, modes, err
		}
		if role == "" {
			return volumes, modes, nil
		}
		var buf bytes.Buffer
		m, err := e.writeVolume(context.Background(), role, &buf)
		if err != nil {
			return volumes, modes, err
		}
		volumes[role] = untar(t, buf.Bytes())
		modes[role] = m
	}
}

func TestRestoreEntriesRewriteEachVolume(t *testing.T) {
	data := writeAgentBackup(t, testAgentManifest("abc123def456", "config", "workspace"), testAgentRecord("abc123def456"),
		dir("volumes/config/", 0o755),
		dir("volumes/config/lost+found/", 0o700),
		dir("volumes/config/.local/", 0o755),
		dir("volumes/config/.local/bin/", 0o755),
		file("volumes/config/.local/bin/tool", "#!/bin/sh\n"),
		// Installers link with absolute targets: kept as they are.
		symlink("volumes/config/.local/bin/claude", "/home/agent/.local/share/claude/versions/2"),
		symlink("volumes/config/rel", ".local/bin/tool"),
		hardlink("volumes/config/tool-copy", "volumes/config/.local/bin/tool"),
		dir("volumes/config/go/pkg/mod/", 0o555),
		file("volumes/config/go/pkg/mod/x.go", "package x\n"),
		file("volumes/workspace/main.go", "package main\n"),
	)
	volumes, modes, err := restoreAll(t, data)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	config := volumes["config"]
	if _, ok := config["lost+found/"]; ok {
		t.Error("lost+found was restored")
	}
	if got := config[".local/bin/tool"]; got.content != "#!/bin/sh\n" || got.typ != tar.TypeReg {
		t.Errorf("tool = %+v", got)
	}
	if got := config[".local/bin/claude"]; got.typ != tar.TypeSymlink || got.link != "/home/agent/.local/share/claude/versions/2" {
		t.Errorf("absolute symlink = %+v", got)
	}
	if got := config["tool-copy"]; got.typ != tar.TypeLink || got.link != ".local/bin/tool" {
		t.Errorf("hard link = %+v", got)
	}
	if got := config["go/pkg/mod/"]; got.typ != tar.TypeDir || got.mode != 0o755 {
		t.Errorf("read-only dir unpacked as %+v, want writable 0755", got)
	}
	if len(modes["config"]) != 1 || modes["config"][0] != (dirMode{Name: "go/pkg/mod", Mode: 0o555}) {
		t.Errorf("modes = %+v", modes["config"])
	}
	if got := volumes["workspace"]["main.go"]; got.content != "package main\n" {
		t.Errorf("workspace main.go = %+v", got)
	}
	for name := range config {
		if strings.HasPrefix(name, "/") || strings.HasPrefix(name, "volumes/") {
			t.Errorf("name %q isn't relative to the volume", name)
		}
	}
}

func TestRestoreEntriesRefuseUnsafeFiles(t *testing.T) {
	m := testAgentManifest("abc123def456", "config", "workspace")
	rec := testAgentRecord("abc123def456")
	cases := map[string][]byte{
		"written through a symbolic link": writeAgentBackup(t, m, rec,
			symlink("volumes/config/etc", "/etc"), file("volumes/config/etc/passwd", "x")),
		"through a relative link to another volume": writeAgentBackup(t, m, rec,
			symlink("volumes/config/ws", "../workspace"), file("volumes/config/ws/main.go", "x")),
		"hard link out of its volume": writeAgentBackup(t, m, rec,
			file("volumes/workspace/a", "x"), hardlink("volumes/workspace/b", "objects/AgentInstance/abc123def456.json")),
		"hard link into another volume": writeAgentBackup(t, m, rec,
			file("volumes/config/a", "x"), hardlink("volumes/workspace/b", "volumes/config/a")),
		"volume not in the manifest": writeAgentBackup(t, m, rec, file("volumes/data/a", "x")),
		"volume continues after another": writeAgentBackup(t, m, rec,
			file("volumes/config/a", "x"), file("volumes/workspace/b", "x"), file("volumes/config/c", "x")),
		"entry outside the volumes": writeAgentBackup(t, m, rec, file("objects/Secret/x.json", "{}")),
		"parent directory":          craftAgentBackup(t, m, rec, file("volumes/config/../../etc/passwd", "x")),
		"absolute name":             craftAgentBackup(t, m, rec, file("/etc/passwd", "x")),
		"absolute hard link":        craftAgentBackup(t, m, rec, file("volumes/config/a", "x"), hardlink("volumes/config/b", "/etc/passwd")),
		"device":                    craftAgentBackup(t, m, rec, testEntry{name: "volumes/config/dev", typ: tar.TypeChar, mode: 0o600}),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := restoreAll(t, data)
			if !errors.Is(err, ErrRestoreEntry) {
				t.Fatalf("err = %v, want ErrRestoreEntry", err)
			}
		})
	}
}

func TestRestoreEntriesDetectCutOffFile(t *testing.T) {
	// Random data doesn't compress: the file spans several age chunks.
	big := make([]byte, 400<<10)
	_, _ = rand.Read(big)
	data := writeAgentBackup(t, testAgentManifest("abc123def456", "workspace"), testAgentRecord("abc123def456"),
		file("volumes/workspace/big", string(big)))
	_, _, err := restoreAll(t, data[:len(data)-20])
	if err == nil || !errors.Is(err, archive.ErrDamaged) {
		t.Fatalf("err = %v, want ErrDamaged", err)
	}
}

func TestReadAgentBackupRefusesOtherFiles(t *testing.T) {
	cp := writeAgentBackup(t, archive.Manifest{Kind: archive.KindControlPlane}, nil)
	r, err := archive.NewReader(bytes.NewReader(cp), testBackupPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadAgentBackup(r); !errors.Is(err, ErrRestoreRefused) {
		t.Errorf("control-plane backup: err = %v, want ErrRestoreRefused", err)
	}
	m := testAgentManifest("abc123def456", "config")
	other := writeAgentBackup(t, m, nil, file("objects/AgentInstance/other.json", "{}"))
	r, err = archive.NewReader(bytes.NewReader(other), testBackupPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadAgentBackup(r); !errors.Is(err, archive.ErrNotAnArchive) {
		t.Errorf("record of another agent: err = %v, want ErrNotAnArchive", err)
	}
	if _, err := archive.NewReader(bytes.NewReader(other), "another long passphrase!"); !errors.Is(err, archive.ErrWrongPassphrase) {
		t.Errorf("wrong passphrase: err = %v", err)
	}
}

func TestRestoreSize(t *testing.T) {
	cases := []struct {
		size   string
		used   int64
		want   string
		raised bool
	}{
		{"1Gi", 100 << 20, "1Gi", false},
		{"1Gi", 900 << 20, "2Gi", true},
		{"20Gi", 10 << 30, "20Gi", false},
		{"", 3 << 30, "4Gi", true},
		{"10Gi", 9 << 30, "12Gi", true},
	}
	for _, c := range cases {
		got, raised := restoreSize(c.size, c.used)
		if got != c.want || raised != c.raised {
			t.Errorf("restoreSize(%q, %d) = %s, %v; want %s, %v", c.size, c.used, got, raised, c.want, c.raised)
		}
	}
}

func TestPlanAgentRestore(t *testing.T) {
	ctx := WithActor(context.Background(), "local:bob")
	p := newTestProvisioner(t, fake.NewSimpleClientset())
	p.creds = fakeCredKinds{"envmine": "env", "sshmine": "ssh"}
	rec := testAgentRecord("abc123def456")
	spec := rec["spec"].(map[string]any)
	spec["sshCredentialId"] = "sshgone"
	spec["sshCredentialName"] = "deploy-key"
	spec["envCredentialIds"] = []any{"envmine", "envgone"}
	spec["envCredentialNames"] = []any{"llm", "old-token"}
	spec["capabilities"] = map[string]any{"toolbox": map[string]any{}, "no-such-capability": map[string]any{}}
	m := testAgentManifest("abc123def456", "config", "workspace", "code-server-data")
	m.Volumes["workspace"] = archive.VolumeInfo{UsedBytes: 6 << 30, Size: "5Gi"}
	data := writeAgentBackup(t, m, rec)
	_, b := openTestBackup(t, data)

	plan, err := p.PlanAgentRestore(ctx, b, AgentRestoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Name != "api-dev" || !plan.NameAvailable {
		t.Errorf("name = %q available=%v (%s)", plan.Name, plan.NameAvailable, plan.NameError)
	}
	if !plan.Unresolved {
		t.Error("two credentials can't be attached: the plan must be unresolved")
	}
	byID := map[string]AgentRestoreCredential{}
	for _, c := range plan.Creds {
		byID[c.ID] = c
	}
	if !byID["envmine"].Available || byID["envgone"].Available || byID["sshgone"].Available || byID["sshgone"].Name != "deploy-key" {
		t.Errorf("credentials = %+v", plan.Creds)
	}
	if len(plan.LeftOutCapabilities) != 1 || plan.LeftOutCapabilities[0] != "no-such-capability" {
		t.Errorf("left-out capabilities = %v", plan.LeftOutCapabilities)
	}
	vols := map[string]AgentRestoreVolume{}
	for _, v := range plan.Volumes {
		vols[v.Role] = v
	}
	if v := vols["workspace"]; !v.Raised || v.RestoreSize != "8Gi" || !v.Restored {
		t.Errorf("workspace = %+v", v)
	}
	if !vols["code-server-data"].Restored {
		t.Error("code-server-data should be restored")
	}
	if err := checkRestorePlan(plan, plan.Checksum); err == nil {
		t.Error("an unresolved plan must be refused")
	}

	opts := AgentRestoreOptions{Name: "api-dev-2", Credentials: map[string]string{"sshgone": "sshmine", "envgone": ""}}
	plan2, err := p.PlanAgentRestore(ctx, b, opts)
	if err != nil {
		t.Fatal(err)
	}
	if plan2.Unresolved || plan2.Name != "api-dev-2" || plan2.Checksum == plan.Checksum {
		t.Fatalf("plan with choices = %+v", plan2)
	}
	if err := checkRestorePlan(plan2, plan2.Checksum); err != nil {
		t.Fatalf("checkRestorePlan: %v", err)
	}
	if err := checkRestorePlan(plan2, plan.Checksum); !errors.Is(err, ErrRestorePlanChanged) {
		t.Errorf("another checksum: err = %v", err)
	}
	again, _ := p.PlanAgentRestore(ctx, b, opts)
	if again.Checksum != plan2.Checksum {
		t.Error("the same file and choices must give the same checksum")
	}

	req, err := restoreCreateRequest(CreateRequest{
		Name: "api-dev", SSHCredentialID: "sshgone", EnvCredentialIDs: []string{"envmine", "envgone"}, EgressProxy: boolPtr(true),
		Capabilities:        map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "no-such-capability": json.RawMessage(`{}`)},
		RestoreConfigFromID: "cfg1",
	}, plan2)
	if err != nil {
		t.Fatal(err)
	}
	if req.Name != "api-dev-2" || req.SSHCredentialID != "sshmine" || len(req.EnvCredentialIDs) != 1 || req.EnvCredentialIDs[0] != "envmine" {
		t.Errorf("request credentials = %q %v", req.SSHCredentialID, req.EnvCredentialIDs)
	}
	if !req.SkipEgressProxyPreferenceValidation {
		t.Fatal("restored proxy preference should follow the current fleet mode without request validation")
	}
	if _, ok := req.Capabilities["no-such-capability"]; ok || req.RestoreConfigFromID != "" || req.StorageWorkspaceSize != "8Gi" {
		t.Errorf("request = %+v", req)
	}

	if _, err := p.PlanAgentRestore(ctx, b, AgentRestoreOptions{Credentials: map[string]string{"sshgone": "envmine"}}); !errors.Is(err, ErrRestoreRefused) {
		t.Errorf("a replacement of another kind: err = %v", err)
	}
	task := testAgentRecord("abc123def456")
	task["spec"].(map[string]any)["mode"] = "task"
	_, tb := openTestBackup(t, writeAgentBackup(t, m, task))
	if _, err := p.PlanAgentRestore(ctx, tb, AgentRestoreOptions{}); !errors.Is(err, ErrRestoreRefused) {
		t.Errorf("task agent: err = %v", err)
	}
}

// fakeRestoreTransfer stands in for the helper pod's requests: each volume
// is collected as the restore writes it.
type fakeRestoreTransfer struct {
	connect     bool
	volumes     map[string]*bytes.Buffer
	invalidated bool
}

func (f *fakeRestoreTransfer) ID() string    { return "transfer123" }
func (f *fakeRestoreTransfer) Token() string { return "token-not-for-logs" }
func (f *fakeRestoreTransfer) Invalidate()   { f.invalidated = true }
func (f *fakeRestoreTransfer) Volume(_ context.Context, role string, _ time.Duration) (io.Writer, func(error), bool, error) {
	if !f.connect || f.invalidated {
		return nil, nil, false, nil
	}
	buf := &bytes.Buffer{}
	f.volumes[role] = buf
	return buf, func(error) {}, true, nil
}

func fillTestSpec(t *testing.T, p *Provisioner) StoredSpec {
	t.Helper()
	spec := StoredSpec{Name: "api-dev", ID: "new123new456", Namespace: "hive-new123new456", AgentType: AgentOpenCode,
		ToolsImageRepository: "tools", ToolsImageTag: "v1", BackupFill: "token"}
	if err := p.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	return spec
}

func fillTestBackup(t *testing.T) []byte {
	return writeAgentBackup(t, testAgentManifest("abc123def456", "config", "workspace", "code-server-data"), testAgentRecord("abc123def456"),
		file("volumes/config/settings.json", "{}"),
		dir("volumes/config/ro/", 0o500),
		file("volumes/workspace/main.go", "package main\n"),
		file("volumes/code-server-data/state", "x"),
	)
}

func TestFillVolumesThroughKubernetesAPI(t *testing.T) {
	p, k8s, ops := newBackupTestProvisioner(t)
	ctx := WithActor(context.Background(), "local:alice")
	spec := fillTestSpec(t, p)
	r, b := openTestBackup(t, fillTestBackup(t))
	plan, err := p.PlanAgentRestore(ctx, b, AgentRestoreOptions{Name: "api-dev-2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.fillVolumes(ctx, spec, b, plan, r, nil); err != nil {
		t.Fatalf("fillVolumes: %v", err)
	}
	pvcs, _ := k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).List(ctx, metav1.ListOptions{})
	if len(pvcs.Items) != 3 {
		t.Fatalf("PVCs = %d, want config, workspace and code-server-data", len(pvcs.Items))
	}
	var unpackedRoles []string
	chmods := 0
	for _, run := range ops.stdinRuns {
		switch run.command[0] {
		case "tar":
			role := strings.TrimPrefix(run.command[len(run.command)-1], restoreMountRoot+"/")
			unpackedRoles = append(unpackedRoles, role)
			files := untar(t, run.input)
			if role == "workspace" && files["main.go"].content != "package main\n" {
				t.Errorf("workspace = %+v", files)
			}
		case "sh":
			chmods++
			if !bytes.Contains(run.input, []byte("500\x00ro\x00")) {
				t.Errorf("chmod input = %q", run.input)
			}
		}
	}
	if strings.Join(unpackedRoles, ",") != "config,workspace,code-server-data" || chmods != 1 {
		t.Errorf("unpacked %v, chmods %d", unpackedRoles, chmods)
	}
	pods, _ := k8s.CoreV1().Pods(spec.Namespace).List(ctx, metav1.ListOptions{})
	if len(pods.Items) != 0 {
		t.Errorf("helper pod left behind: %d", len(pods.Items))
	}
}

func TestFillVolumesDirect(t *testing.T) {
	p, k8s, ops := newBackupTestProvisioner(t)
	withInternalTLS(p)
	ops.tarRC = "0\n0"
	ctx := WithActor(context.Background(), "local:alice")
	spec := fillTestSpec(t, p)
	r, b := openTestBackup(t, fillTestBackup(t))
	plan, err := p.PlanAgentRestore(ctx, b, AgentRestoreOptions{Name: "api-dev-2"})
	if err != nil {
		t.Fatal(err)
	}
	var podSeen *corev1.Pod
	k8s.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		podSeen = action.(k8stesting.CreateAction).GetObject().(*corev1.Pod).DeepCopy()
		return false, nil, nil
	})
	transfer := &fakeRestoreTransfer{connect: true, volumes: map[string]*bytes.Buffer{}}
	if err := p.fillVolumes(ctx, spec, b, plan, r, transfer); err != nil {
		t.Fatalf("fillVolumes: %v", err)
	}
	if got := untar(t, transfer.volumes["config"].Bytes()); got["settings.json"].content != "{}" {
		t.Errorf("config = %+v", got)
	}
	if _, ok := transfer.volumes["code-server-data"]; !ok {
		t.Error("code-server-data was not sent")
	}
	for _, run := range ops.stdinRuns {
		if run.command[0] == "tar" {
			t.Errorf("the Kubernetes API was used: %v", run.command)
		}
	}
	if podSeen == nil || podSeen.Labels[transferLabel] != "true" {
		t.Fatalf("helper pod = %+v", podSeen)
	}
	c := podSeen.Spec.Containers[0]
	if !strings.Contains(strings.Join(c.Command, " "), "/volumes/$role") || c.Command[len(c.Command)-3] != "config" || c.Command[len(c.Command)-2] != "workspace" || c.Command[len(c.Command)-1] != "code-server-data" {
		t.Errorf("command = %v", c.Command)
	}
	for _, m := range c.VolumeMounts {
		if (m.Name == "config" || m.Name == "workspace" || m.Name == "code-server-data") && (m.ReadOnly || m.MountPath != restoreMountRoot+"/"+m.Name) {
			t.Errorf("mount %+v", m)
		}
	}
	for _, e := range c.Env {
		if strings.Contains(e.Value, "token") {
			t.Errorf("the token is in the environment: %s", e.Name)
		}
	}
}

func TestFillVolumesFallsBackWhenHelperDoesNotConnect(t *testing.T) {
	p, _, ops := newBackupTestProvisioner(t)
	withInternalTLS(p)
	p.backupConnectWait = time.Millisecond
	ctx := WithActor(context.Background(), "local:alice")
	spec := fillTestSpec(t, p)
	r, b := openTestBackup(t, fillTestBackup(t))
	plan, _ := p.PlanAgentRestore(ctx, b, AgentRestoreOptions{Name: "api-dev-2"})
	transfer := &fakeRestoreTransfer{volumes: map[string]*bytes.Buffer{}}
	if err := p.fillVolumes(ctx, spec, b, plan, r, transfer); err != nil {
		t.Fatalf("fillVolumes: %v", err)
	}
	if !transfer.invalidated {
		t.Error("the transfer must be invalidated before falling back")
	}
	tars := 0
	for _, run := range ops.stdinRuns {
		if run.command[0] == "tar" {
			tars++
		}
	}
	if tars != 3 {
		t.Errorf("unpacked through the Kubernetes API %d times, want 3", tars)
	}
}

func TestFillVolumesRefusesUnsafeEntryBeforeUnpacking(t *testing.T) {
	p, _, ops := newBackupTestProvisioner(t)
	ctx := WithActor(context.Background(), "local:alice")
	spec := fillTestSpec(t, p)
	data := writeAgentBackup(t, testAgentManifest("abc123def456", "config"), testAgentRecord("abc123def456"),
		symlink("volumes/config/etc", "/etc"), file("volumes/config/etc/passwd", "x"))
	r, b := openTestBackup(t, data)
	plan, _ := p.PlanAgentRestore(ctx, b, AgentRestoreOptions{Name: "api-dev-2"})
	err := p.fillVolumes(ctx, spec, b, plan, r, nil)
	if !errors.Is(err, ErrRestoreEntry) {
		t.Fatalf("err = %v, want ErrRestoreEntry", err)
	}
	for _, run := range ops.stdinRuns {
		if bytes.Contains(run.input, []byte("passwd")) {
			t.Error("the refused entry reached the helper pod")
		}
	}
}

func TestRestoreFollowerKeepsBackupImageWhenCatalogImageLacksRequiredTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(role.With(context.Background(), "admin"), 25*time.Millisecond)
	defer cancel()
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v2", IsDefault: true, Tools: []string{"git"}}}, nil); err != nil {
		t.Fatal(err)
	}
	record := testAgentRecord("abc123def456")
	spec := record["spec"].(map[string]any)
	spec["toolsImageRepository"], spec["toolsImageTag"] = "repo/tools", "v1"
	spec["followedToolboxImageId"], spec["followedToolboxImageName"] = "stable-id", "Developer"
	spec["capabilities"] = map[string]any{"toolbox": map[string]any{}, "buildkit": map[string]any{}}
	reader, backup := openTestBackup(t, writeAgentBackup(t, testAgentManifest("abc123def456"), record))
	plan, err := p.PlanAgentRestore(ctx, backup, AgentRestoreOptions{Name: "restore-toolbox"})
	if err != nil {
		t.Fatal(err)
	}
	var created *StoredSpec
	dyn := p.store.dyn.(*dynamicfake.FakeDynamicClient)
	dyn.PrependReactor("create", "agentinstances", func(action k8stesting.Action) (bool, runtime.Object, error) {
		obj := action.(k8stesting.CreateAction).GetObject().(*unstructured.Unstructured)
		cr, err := fromUnstructured(obj)
		if err != nil {
			return true, nil, err
		}
		stored := crToSpec(cr)
		created = &stored
		return false, nil, nil
	})
	_, err = p.RestoreNewAgent(ctx, backup, plan, plan.Checksum, CreateRequest{
		Name: plan.Name, AgentType: string(backup.Spec.AgentType), Capabilities: backup.Spec.Capabilities,
		ToolsImageRepository: backup.Spec.ToolsImageRepository, ToolsImageTag: backup.Spec.ToolsImageTag,
	}, reader, nil)
	if err == nil || created == nil {
		t.Fatalf("RestoreNewAgent error = %v; captured create = %v", err, created)
	}
	if created.FollowedToolboxImageID != "stable-id" || created.FollowedToolboxImageName != "Developer" || created.ToolsImageRepository != "repo/tools" || created.ToolsImageTag != "v1" {
		t.Fatalf("restored toolbox = follow %q/%q image %s:%s", created.FollowedToolboxImageID, created.FollowedToolboxImageName, created.ToolsImageRepository, created.ToolsImageTag)
	}
	reason := followedToolboxImageUpdateReason(*created, []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v2", Tools: []string{"git"}}}, p.loadExtensionEntries(context.Background()))
	if !strings.Contains(reason, "missing buildctl required by buildkit") {
		t.Fatalf("restored follower update reason = %q", reason)
	}
}

func TestBackupFillStep(t *testing.T) {
	p := newTestProvisioner(t, fake.NewSimpleClientset())
	ctx := context.Background()
	if err := p.backupFillStep(ctx, StoredSpec{BackupFill: "unknown"}); !errors.Is(err, errBackupFillLost) {
		t.Errorf("lost fill: err = %v", err)
	}
	token, fill := p.fills.add()
	result := make(chan error, 1)
	go func() { result <- p.backupFillStep(ctx, StoredSpec{BackupFill: token}) }()
	select {
	case <-fill.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("the controller didn't mark the fill ready")
	}
	select {
	case err := <-result:
		t.Fatalf("the step returned before the fill finished: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	fill.finish(errors.New("boom"))
	if err := <-result; err == nil || err.Error() != "boom" {
		t.Errorf("failed fill: err = %v", err)
	}
	// A create that starts over must not install over removed volumes.
	if err := p.backupFillStep(ctx, StoredSpec{BackupFill: token}); !errors.Is(err, errBackupFillAgain) {
		t.Errorf("second pass: err = %v", err)
	}
	token2, fill2 := p.fills.add()
	fill2.finish(nil)
	if err := p.backupFillStep(ctx, StoredSpec{BackupFill: token2}); err != nil {
		t.Errorf("filled: err = %v", err)
	}
}
