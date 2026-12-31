package restore

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

var agentsGVR = schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentinstances"}

// writeFixture is the source install of sourceBackup plus a child agent
// with a status, a user template and an edited built-in definition.
func writeFixture() []runtime.Object {
	child := agent("achild", "echo", "old-slow")
	_ = unstructured.SetNestedField(child.Object, "aconnect", "spec", "parentId")
	_ = unstructured.SetNestedMap(child.Object, map[string]interface{}{"createdAt": "2026-11-01T00:00:00Z", "taskStatus": "Succeeded", "phase": "Running"}, "status")
	return []runtime.Object{
		child,
		custom("AgentTemplate", "tpl1", map[string]interface{}{"name": "My Template", "owner": "local:alice"}, nil),
		custom("AgentDefinition", "claude", map[string]interface{}{"image": "edited"}, nil),
	}
}

func loadWith(t *testing.T, secretValues bool) *Backup {
	t.Helper()
	b, err := Load(bytes.NewReader(sourceBackupWith(t, secretValues, writeFixture()...)), restorePass, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var replacements = map[string]string{"old-fast": "new-fast", "old-conflict": "new-fast"}

func writeOpts() WriteOptions {
	return WriteOptions{Options: Options{StorageClassReplacements: replacements}, Checksum: "sum-1"}
}

func getAgent(t *testing.T, c Cluster, id string) *unstructured.Unstructured {
	t.Helper()
	obj, err := c.Dynamic.Resource(agentsGVR).Namespace("agenthive").Get(context.Background(), id, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("agent %s: %v", id, err)
	}
	return obj
}

func TestWriteFreshInstall(t *testing.T) {
	ctx := context.Background()
	c := freshInstall()
	var created []string
	c.Dynamic.(*dynamicfake.FakeDynamicClient).PrependReactor("create", "agentinstances", func(a k8stesting.Action) (bool, runtime.Object, error) {
		created = append(created, a.(k8stesting.CreateAction).GetObject().(*unstructured.Unstructured).GetName())
		return false, nil, nil
	})
	res, err := loadWith(t, true).Write(ctx, c, writeOpts())
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if !res.RestartNeeded {
		t.Error("no restart asked for")
	}
	state, err := ReadState(ctx, c.Kubernetes, "agenthive")
	if err != nil || state == nil || state.Phase != PhaseRestart || state.Checksum != "sum-1" {
		t.Fatalf("state = %+v, %v", state, err)
	}
	// Parents before children; otherwise by name.
	if strings.Join(created, ",") != "aconflict,aconnect,anotdep,await,achild" {
		t.Errorf("agents created in the order %v", created)
	}
	for _, id := range created {
		a := getAgent(t, c, id)
		if a.GetAnnotations()[backup.HoldAnnotation] != backup.HoldPending || len(a.GetFinalizers()) != 0 {
			t.Errorf("agent %s: annotations %v finalizers %v", id, a.GetAnnotations(), a.GetFinalizers())
		}
	}
	child := getAgent(t, c, "achild")
	if v, _, _ := unstructured.NestedString(child.Object, "status", "createdAt"); v != "2026-11-01T00:00:00Z" {
		t.Errorf("child status createdAt = %q", v)
	}
	if _, found, _ := unstructured.NestedString(child.Object, "status", "phase"); found {
		t.Error("the observed phase was restored")
	}
	// Storage classes: replaced for agents that will be created again and
	// the fleet default; a connected agent keeps its own.
	for id, want := range map[string]string{"aconnect": "old-fast", "aconflict": "new-fast", "anotdep": "old-slow"} {
		if got := specString(getAgent(t, c, id), "storageClassName"); got != want {
			t.Errorf("agent %s storage class = %q, want %q", id, got, want)
		}
	}
	settings, _ := c.Kubernetes.CoreV1().ConfigMaps("agenthive").Get(ctx, "agent-settings", metav1.GetOptions{})
	if settings.Data["global.storageClassName"] != "new-fast" {
		t.Errorf("fleet storage class = %q", settings.Data["global.storageClassName"])
	}
	// The built-in definition is written over with the backup's version.
	def, _ := c.Dynamic.Resource(schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentdefinitions"}).Namespace("agenthive").Get(ctx, "claude", metav1.GetOptions{})
	if specString(def, "image") != "edited" || state.Counts["AgentDefinition"][ResultReplaced] != 1 {
		t.Errorf("definition = %v, counts %v", def.Object["spec"], state.Counts["AgentDefinition"])
	}
	// The webhook's Secret belongs to the webhook it was restored with.
	hookSecret, err := c.Kubernetes.CoreV1().Secrets("agenthive").Get(ctx, "hook-one", metav1.GetOptions{})
	if err != nil || len(hookSecret.OwnerReferences) != 1 || hookSecret.OwnerReferences[0].Kind != "AgentWebhook" || hookSecret.OwnerReferences[0].Name != "hook-one" {
		t.Errorf("webhook Secret = %+v, %v", hookSecret, err)
	}
	claim, err := c.Kubernetes.CoreV1().ConfigMaps("agenthive").Get(ctx, backup.TemplateNameClaim("local:alice", "My Template"), metav1.GetOptions{})
	if err != nil || claim.Data["template"] != "tpl1" {
		t.Errorf("template claim = %+v, %v", claim, err)
	}
	if _, err := c.Kubernetes.CoreV1().Secrets("agenthive").Get(ctx, "credential-c1", metav1.GetOptions{}); err != nil {
		t.Errorf("credential Secret: %v", err)
	}
	cred, _ := c.Kubernetes.CoreV1().ConfigMaps("agenthive").Get(ctx, "credential-c1", metav1.GetOptions{})
	if cred.Annotations[backup.NeedsValueAnnotation] != "" {
		t.Error("a credential with its values is marked as needing one")
	}
	assertNoSecretValues(t, state)
	assertNoSecretValues(t, res)
}

func TestWriteWithoutSecretValues(t *testing.T) {
	ctx := context.Background()
	c := freshInstall()
	if _, err := loadWith(t, false).Write(ctx, c, writeOpts()); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cred, err := c.Kubernetes.CoreV1().ConfigMaps("agenthive").Get(ctx, "credential-c1", metav1.GetOptions{})
	if err != nil || cred.Annotations[backup.NeedsValueAnnotation] != "true" {
		t.Errorf("credential = %+v, %v", cred, err)
	}
	if _, err := c.Kubernetes.CoreV1().Secrets("agenthive").Get(ctx, "credential-c1", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("credential Secret without values: %v", err)
	}
	hook, _ := c.Dynamic.Resource(schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentwebhooks"}).Namespace("agenthive").Get(ctx, "hook-one", metav1.GetOptions{})
	if hook.GetAnnotations()[backup.NeedsSecretAnnotation] != "true" {
		t.Errorf("webhook annotations = %v", hook.GetAnnotations())
	}
	// The new install's own admin account stays.
	if _, err := c.Kubernetes.CoreV1().Secrets("agenthive").Get(ctx, "agenthive-local-users", metav1.GetOptions{}); err != nil {
		t.Errorf("the new install's accounts: %v", err)
	}
}

func TestWriteLeavesOutAPIKeys(t *testing.T) {
	ctx := context.Background()
	c := freshInstall()
	opts := writeOpts()
	opts.LeaveOutAPIKeys = true
	res, err := loadWith(t, true).Write(ctx, c, opts)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if _, err := c.Kubernetes.CoreV1().Secrets("agenthive").Get(ctx, "agenthive-key-k1", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("left-out API key: %v", err)
	}
	if res.State.Counts["Secret"][ResultSkipped] != 1 || !res.State.LeaveOutAPIKeys {
		t.Errorf("state = %+v", res.State)
	}
	// The new install's own key is kept.
	if _, err := c.Kubernetes.CoreV1().Secrets("agenthive").Get(ctx, "agenthive-key-admin", metav1.GetOptions{}); err != nil {
		t.Errorf("the new install's key: %v", err)
	}
}

func TestWriteRestoresTeamOwnerAndAgentReferences(t *testing.T) {
	ctx := context.Background()
	objects := append(writeFixture(), custom("Team", "team-team1", map[string]interface{}{
		"name": "engineering", "owner": "local:alice",
		"agents": []interface{}{
			map[string]interface{}{"agentId": "achild", "role": "developer", "description": "Builds features"},
			map[string]interface{}{"agentId": "not-restored", "role": "reviewer"},
		},
	}, nil))
	b, err := Load(bytes.NewReader(sourceBackupWith(t, true, objects...)), restorePass, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	c := freshInstall()
	if _, err := b.Write(ctx, c, writeOpts()); err != nil {
		t.Fatalf("Write: %v", err)
	}
	teamsGVR := schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "teams"}
	got, err := c.Dynamic.Resource(teamsGVR).Namespace("agenthive").Get(ctx, "team-team1", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	owner, _, _ := unstructured.NestedString(got.Object, "spec", "owner")
	agents, _, _ := unstructured.NestedSlice(got.Object, "spec", "agents")
	if owner != "local:alice" || len(agents) != 2 {
		t.Fatalf("restored owner=%q agents=%#v", owner, agents)
	}
	first, _ := agents[0].(map[string]interface{})
	second, _ := agents[1].(map[string]interface{})
	if first["agentId"] != "achild" || second["agentId"] != "not-restored" {
		t.Fatalf("restored agent references=%#v", agents)
	}
}

func TestWriteRefusals(t *testing.T) {
	ctx := context.Background()
	b := loadWith(t, true)
	nonEmpty := freshInstall(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "credential-x", Namespace: "agenthive"}})
	if _, err := b.Write(ctx, nonEmpty, writeOpts()); !errors.Is(err, ErrNotEmpty) || !strings.Contains(err.Error(), "Secret/credential-x") {
		t.Errorf("non-empty install: %v", err)
	}
	if s, _ := ReadState(ctx, nonEmpty.Kubernetes, "agenthive"); s != nil {
		t.Errorf("a refused restore left a state: %+v", s)
	}
	nonEmptyTeams := freshInstall()
	teamsGVR := schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "teams"}
	team := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "agenthive.io/v1alpha1", "kind": "Team",
		"metadata": map[string]interface{}{"name": "team-existing", "namespace": "agenthive"},
		"spec":     map[string]interface{}{"name": "existing", "owner": "local:alice", "agents": []interface{}{}},
	}}
	if _, err := nonEmptyTeams.Dynamic.Resource(teamsGVR).Namespace("agenthive").Create(ctx, team, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write(ctx, nonEmptyTeams, writeOpts()); !errors.Is(err, ErrNotEmpty) || !strings.Contains(err.Error(), "Team/team-existing") {
		t.Errorf("install with a team: %v", err)
	}
	if _, err := b.Write(ctx, freshInstall(), WriteOptions{Checksum: "sum-1"}); !errors.Is(err, ErrStorageClass) {
		t.Errorf("missing storage classes: %v", err)
	}
	if _, err := b.Write(ctx, freshInstall(), WriteOptions{Options: Options{StorageClassReplacements: replacements}}); err == nil {
		t.Error("a restore without a checksum was accepted")
	}
}

func TestWriteContinuesAfterFailure(t *testing.T) {
	ctx := context.Background()
	c := freshInstall()
	failed := false
	c.Dynamic.(*dynamicfake.FakeDynamicClient).PrependReactor("create", "agentinstances", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.(k8stesting.CreateAction).GetObject().(*unstructured.Unstructured).GetName() == "anotdep" && !failed {
			failed = true
			return true, nil, errors.New("the API server went away")
		}
		return false, nil, nil
	})
	b := loadWith(t, true)
	res, err := b.Write(ctx, c, writeOpts())
	if err == nil || res == nil || res.State.Phase != PhaseIncomplete || !strings.Contains(res.State.Error, "AgentInstance/anotdep") {
		t.Fatalf("first attempt: %+v, %v", res, err)
	}
	if active, reason, _ := Active(ctx, c.Kubernetes, "agenthive"); !active || !strings.Contains(reason, "incomplete") {
		t.Errorf("active = %v, %q", active, reason)
	}
	// Another file can't take over an incomplete restore.
	other := writeOpts()
	other.Checksum = "sum-2"
	if _, err := b.Write(ctx, c, other); !errors.Is(err, ErrOtherRestore) {
		t.Errorf("another file: %v", err)
	}
	res, err = b.Write(ctx, c, writeOpts())
	if err != nil || !res.RestartNeeded {
		t.Fatalf("second attempt: %+v, %v", res, err)
	}
	if res.State.Counts["AgentInstance"][ResultUnchanged] != 2 || res.State.Counts["AgentInstance"][ResultCreated] != 3 {
		t.Errorf("agent results on resume = %v", res.State.Counts["AgentInstance"])
	}
	if _, err := b.Write(ctx, c, writeOpts()); !errors.Is(err, ErrRestoreWritten) {
		t.Errorf("third attempt: %v", err)
	}
}

func TestWriteNeverTouchesALiveRecord(t *testing.T) {
	ctx := context.Background()
	live := agent("anotdep", "bravo", "live-class")
	c := freshInstall(live)
	// As if an earlier attempt with this file had stopped.
	if err := writeState(ctx, c.Kubernetes, "agenthive", &State{Phase: PhaseWriting, Checksum: "sum-1"}); err != nil {
		t.Fatal(err)
	}
	_, err := loadWith(t, true).Write(ctx, c, writeOpts())
	if !errors.Is(err, ErrNotOnHold) {
		t.Fatalf("Write: %v", err)
	}
	if got := specString(getAgent(t, c, "anotdep"), "storageClassName"); got != "live-class" {
		t.Errorf("the live record was changed: storage class %q", got)
	}
}

func TestParentsFirst(t *testing.T) {
	mk := func(id, parent string) *unstructured.Unstructured {
		a := agent(id, id, "")
		if parent != "" {
			_ = unstructured.SetNestedField(a.Object, parent, "spec", "parentId")
		}
		return a
	}
	agents := []*unstructured.Unstructured{mk("c", "b"), mk("b", "a"), mk("a", ""), mk("x", "missing"), mk("l1", "l2"), mk("l2", "l1")}
	var names []string
	for _, a := range parentsFirst(agents) {
		names = append(names, a.GetName())
	}
	pos := map[string]int{}
	for i, n := range names {
		pos[n] = i
	}
	if len(names) != 6 || pos["a"] > pos["b"] || pos["b"] > pos["c"] {
		t.Errorf("order = %v", names)
	}
}

func TestRestoreStateActive(t *testing.T) {
	ctx := context.Background()
	c := freshInstall()
	if active, _, err := Active(ctx, c.Kubernetes, "agenthive"); active || err != nil {
		t.Fatalf("no state: %v %v", active, err)
	}
	for phase, want := range map[Phase]bool{PhaseWriting: true, PhaseIncomplete: true, PhaseRestart: true, PhaseConnecting: true, PhaseDone: false} {
		if err := writeState(ctx, c.Kubernetes, "agenthive", &State{Phase: phase}); err != nil {
			t.Fatal(err)
		}
		if active, reason, _ := Active(ctx, c.Kubernetes, "agenthive"); active != want || (want && reason == "") {
			t.Errorf("phase %s: active %v reason %q", phase, active, reason)
		}
	}
	cm, _ := c.Kubernetes.CoreV1().ConfigMaps("agenthive").Get(ctx, StateConfigMap, metav1.GetOptions{})
	cm.Data[stateKey] = "{not json"
	_, _ = c.Kubernetes.CoreV1().ConfigMaps("agenthive").Update(ctx, cm, metav1.UpdateOptions{})
	if active, _, _ := Active(ctx, c.Kubernetes, "agenthive"); !active {
		t.Error("an unreadable state doesn't block")
	}
}

func TestRestorePhasesAfterWriting(t *testing.T) {
	ctx := context.Background()
	c := freshInstall()
	if ok, _ := AllowsConnecting(ctx, c.Kubernetes, "agenthive"); !ok {
		t.Error("no restore blocks connecting")
	}
	if moved, _ := MarkRestarted(ctx, c.Kubernetes, "agenthive", time.Now()); moved {
		t.Error("moved without a restore")
	}
	for _, phase := range []Phase{PhaseWriting, PhaseIncomplete, PhaseRestart} {
		_ = writeState(ctx, c.Kubernetes, "agenthive", &State{Phase: phase, Checksum: "x"})
		if ok, _ := AllowsConnecting(ctx, c.Kubernetes, "agenthive"); ok {
			t.Errorf("connecting allowed in %s", phase)
		}
	}
	if moved, err := MarkRestarted(ctx, c.Kubernetes, "agenthive", time.Now()); !moved || err != nil {
		t.Fatalf("MarkRestarted: %v %v", moved, err)
	}
	if ok, _ := AllowsConnecting(ctx, c.Kubernetes, "agenthive"); !ok {
		t.Error("connecting not allowed after the restart")
	}
	if done, _ := FinishConnecting(ctx, c.Kubernetes, "agenthive", 1, nil, time.Now()); done {
		t.Error("finished with an agent waiting")
	}
	if done, err := FinishConnecting(ctx, c.Kubernetes, "agenthive", 0, []string{"a1"}, time.Now()); !done || err != nil {
		t.Fatalf("FinishConnecting: %v %v", done, err)
	}
	s, _ := ReadState(ctx, c.Kubernetes, "agenthive")
	if s.Active() || len(s.Entries) != 1 || s.Entries[0].Name != "a1" || s.Entries[0].Result != ResultSkipped {
		t.Errorf("state = %+v", s)
	}
}

func TestWriteReportsChatSkippedWhenServiceIsOff(t *testing.T) {
	b := loadWith(t, false)
	b.Manifest.Includes.Chat = true
	opts := writeOpts()
	opts.ChatUnavailable = true
	res, err := b.Write(context.Background(), freshInstall(), opts)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range res.State.Entries {
		if entry.Kind == "Chat" && entry.Result == ResultSkipped && strings.Contains(entry.Reason, "not enabled") {
			found = true
		}
	}
	if !found {
		t.Fatalf("chat skip missing from restore report: %+v", res.State.Entries)
	}
}

func TestWriteImportsChatAndGoesOnWhenItFails(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		result string
	}{{"works", nil, ResultCreated}, {"fails", errors.New("service down"), ResultFailed}} {
		t.Run(tc.name, func(t *testing.T) {
			b := loadWith(t, false)
			b.Manifest.Includes.Chat = true
			b.ChatExport = []byte("{}")
			calls := 0
			opts := writeOpts()
			opts.ImportChat = func(context.Context) error { calls++; return tc.err }
			res, err := b.Write(context.Background(), freshInstall(), opts)
			if err != nil || !res.RestartNeeded || res.State.Phase != PhaseRestart {
				t.Fatalf("res=%+v err=%v", res, err)
			}
			if calls != 1 || res.State.Counts["Chat"][tc.result] != 1 {
				t.Fatalf("calls=%d counts=%v", calls, res.State.Counts)
			}
		})
	}
}
