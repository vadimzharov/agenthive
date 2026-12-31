package restore

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/backup/archive"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

// Values that must never leave the Secrets they're stored in.
var fixtureSecretValues = []string{"credential-private-value", "digest-private-value", "webhook-private-value", "users-private-value"}

var listKinds = map[schema.GroupVersionResource]string{
	{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentinstances"}:    "AgentInstanceList",
	{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentdefinitions"}:  "AgentDefinitionList",
	{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentwebhooks"}:     "AgentWebhookList",
	{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentcapabilities"}: "AgentCapabilityList",
	{Group: "agenthive.io", Version: "v1alpha1", Resource: "agenttemplates"}:    "AgentTemplateList",
	{Group: "agenthive.io", Version: "v1alpha1", Resource: "egresspresets"}:     "EgressPresetList",
	{Group: "agenthive.io", Version: "v1alpha1", Resource: "teams"}:             "TeamList",
}

func custom(kind, name string, spec map[string]interface{}, annotations map[string]string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "agenthive.io/v1alpha1", "kind": kind,
		"metadata": map[string]interface{}{"name": name, "namespace": "agenthive"},
		"spec":     spec,
	}}
	if annotations != nil {
		obj.SetAnnotations(annotations)
	}
	return obj
}

func agent(id, name, storageClass string) *unstructured.Unstructured {
	return custom("AgentInstance", id, map[string]interface{}{
		"name": name, "owner": "local:alice", "agentType": "claude",
		"storageClassName": storageClass, "runtimeClassName": "gvisor",
		"cpuMillis": int64(1500),
	}, nil)
}

type secretLister []metav1.PartialObjectMetadata

func (l secretLister) ListSecretMetadata(context.Context, string) (*metav1.PartialObjectMetadataList, error) {
	return &metav1.PartialObjectMetadataList{Items: l}, nil
}

// sourceBackup builds a backup of an install with four agents, a webhook,
// a credential, a personal API key and fleet settings, through the same
// Collect the backup command uses.
func sourceBackup(t *testing.T) []byte {
	t.Helper()
	return sourceBackupWith(t, true)
}

// sourceBackupWith is sourceBackup with or without secret values, and with
// extra custom objects in the source install.
func sourceBackupWith(t *testing.T, secretValues bool, extra ...runtime.Object) []byte {
	t.Helper()
	ctx := context.Background()
	configMaps := []runtime.Object{
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "agent-settings", Namespace: "agenthive"}, Data: map[string]string{"global.storageClassName": "old-fast"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "credential-c1", Namespace: "agenthive"}, Data: map[string]string{"name": "github"}},
	}
	secrets := []*corev1.Secret{
		{ObjectMeta: metav1.ObjectMeta{Name: "credential-c1", Namespace: "agenthive"}, Data: map[string][]byte{"GH_TOKEN": []byte("credential-private-value")}},
		{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-key-k1", Namespace: "agenthive"}, Data: map[string][]byte{"digest": []byte("digest-private-value")}},
		{ObjectMeta: metav1.ObjectMeta{Name: "hook-one", Namespace: "agenthive"}, Data: map[string][]byte{"secret": []byte("webhook-private-value")}},
		{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-local-users", Namespace: "agenthive"}, Data: map[string][]byte{"users": []byte("users-private-value")}},
	}
	objects := append([]runtime.Object{}, configMaps...)
	lister := secretLister{}
	for _, s := range secrets {
		objects = append(objects, s)
		lister = append(lister, metav1.PartialObjectMetadata{ObjectMeta: s.ObjectMeta})
	}
	kube := k8sfake.NewSimpleClientset(objects...)
	sourceObjects := append([]runtime.Object{
		agent("aconnect", "alpha", "old-fast"),
		agent("anotdep", "bravo", "old-slow"),
		agent("aconflict", "charlie", "old-conflict"),
		agent("await", "delta", "old-wait"),
		custom("AgentWebhook", "hook-one", map[string]interface{}{"name": "Hook", "keep": int64(20)}, nil),
	}, extra...)
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds, sourceObjects...)
	collection, err := backup.Collect(ctx, kube, dyn, lister, backup.CollectOptions{Namespace: "agenthive", IncludeSecretValues: secretValues})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w, err := archive.NewWriter(&out, restorePass, archive.Manifest{
		Kind: archive.KindControlPlane, CreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), AgentHiveVersion: "v0.9.0",
		Namespace: "agenthive", Service: "agenthive-old", AuthMode: "none",
		Includes: &archive.Includes{SecretValues: secretValues}, Counts: collection.Counts,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range collection.Objects {
		if err := w.AddJSON("objects/"+obj.GetKind()+"/"+obj.GetName()+".json", obj.Object); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// freshInstall is what a new install has before anything is created: its
// own admin account and key, settings, migration markers and built-ins.
func freshInstall(extra ...runtime.Object) Cluster {
	objects := []runtime.Object{
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "agent-settings", Namespace: "agenthive"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-capability-migration", Namespace: "agenthive"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-opencode-seed-migration", Namespace: "agenthive"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-known-users", Namespace: "agenthive"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "template-name-abc", Namespace: "agenthive"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-local-users", Namespace: "agenthive"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-key-admin", Namespace: "agenthive"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-session-key", Namespace: "agenthive"}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-aconnect", Labels: map[string]string{instanceIDLabel: "aconnect"}}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-aconflict", Labels: map[string]string{instanceIDLabel: "someone-else"}}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-await", Labels: map[string]string{instanceIDLabel: "await"}, DeletionTimestamp: &metav1.Time{Time: time.Now()}, Finalizers: []string{"kubernetes"}}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-newer", Labels: map[string]string{instanceIDLabel: "newer"}}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kube-system"}},
		&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: "new-fast"}},
		&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: "old-slow"}},
	}
	seeded := map[string]string{"agenthive.io/seeded-spec-hash": "h"}
	var dynObjects []runtime.Object
	dynObjects = append(dynObjects,
		custom("AgentTemplate", "builtin-template", map[string]interface{}{}, map[string]string{"agenthive.io/built-in-template": "true"}),
		custom("AgentDefinition", "claude", map[string]interface{}{}, seeded),
		custom("AgentCapability", "toolbox", map[string]interface{}{}, seeded),
		custom("EgressPreset", "github", map[string]interface{}{}, seeded),
	)
	for _, obj := range extra {
		if _, ok := obj.(*unstructured.Unstructured); ok {
			dynObjects = append(dynObjects, obj)
		} else {
			objects = append(objects, obj)
		}
	}
	return Cluster{
		Kubernetes: k8sfake.NewSimpleClientset(objects...),
		Dynamic:    dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds, dynObjects...),
		Namespace:  "agenthive", Service: "agenthive", AuthMode: "local",
	}
}

func loadSource(t *testing.T) *Backup {
	t.Helper()
	b, err := Load(bytes.NewReader(sourceBackup(t)), restorePass, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPlanRoundTripFreshInstall(t *testing.T) {
	b := loadSource(t)
	p, err := b.Plan(context.Background(), freshInstall(), Options{StorageClassReplacements: map[string]string{"old-fast": "new-fast"}})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Empty || len(p.Found) != 0 {
		t.Fatalf("fresh install: empty=%v found=%v", p.Empty, p.Found)
	}
	outcomes := map[string]string{}
	var names []string
	for _, a := range p.Agents {
		outcomes[a.ID] = a.Outcome
		names = append(names, a.Name)
		if a.Owner != "local:alice" || a.AgentType != "claude" {
			t.Errorf("agent %s: owner %q type %q", a.ID, a.Owner, a.AgentType)
		}
	}
	want := map[string]string{"aconnect": OutcomeConnect, "anotdep": OutcomeNotDeployed, "aconflict": OutcomeConflict, "await": OutcomeWait}
	for id, outcome := range want {
		if outcomes[id] != outcome {
			t.Errorf("agent %s outcome = %q, want %q", id, outcomes[id], outcome)
		}
	}
	if strings.Join(names, ",") != "alpha,bravo,charlie,delta" {
		t.Errorf("agents not sorted by name: %v", names)
	}
	if strings.Join(p.UnknownNamespaces, ",") != "hive-newer" {
		t.Errorf("unknown namespaces = %v", p.UnknownNamespaces)
	}
	// The fleet default old-fast is replaced by new-fast; bravo (not
	// deployed) keeps old-slow, which exists; charlie (conflict) needs
	// old-conflict, which doesn't. Connected and waiting agents keep theirs.
	if got := strings.Join(p.StorageClasses, ","); got != "new-fast,old-conflict,old-slow" {
		t.Errorf("storage classes = %s", got)
	}
	if got := strings.Join(p.UnresolvedStorageClasses, ","); got != "old-conflict" {
		t.Errorf("unresolved storage classes = %s", got)
	}
	diffs := map[string]Difference{}
	for _, d := range p.Differences {
		diffs[d.Field] = d
	}
	if diffs["runtimeClass"].Backup != "gvisor" || diffs["service"].Backup != "agenthive-old" || diffs["auth.mode"].Current != "local" {
		t.Errorf("differences = %+v", p.Differences)
	}
	if _, ok := diffs["namespace"]; ok {
		t.Errorf("same namespace reported as a difference")
	}
	if p.APIKeys != 1 || !p.SecretValues || p.Counts["AgentInstance"] != 4 || p.AgentHiveVersion != "v0.9.0" || p.DataVersion != archive.DataVersion {
		t.Errorf("plan summary = keys %d secrets %v counts %v version %q data %d", p.APIKeys, p.SecretValues, p.Counts, p.AgentHiveVersion, p.DataVersion)
	}
	assertNoSecretValues(t, p)
}

func TestPlanStorageClassUnresolvedWithoutReplacement(t *testing.T) {
	p, err := loadSource(t).Plan(context.Background(), freshInstall(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.UnresolvedStorageClasses, ","); got != "old-conflict,old-fast" {
		t.Errorf("unresolved storage classes = %s", got)
	}
}

func TestPlanNonEmptyInstall(t *testing.T) {
	cluster := freshInstall(
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "credential-x", Namespace: "agenthive"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-skill-y", Namespace: "agenthive"}},
		agent("other", "echo", ""),
		custom("AgentWebhook", "hook-two", map[string]interface{}{}, nil),
		custom("AgentTemplate", "mine", map[string]interface{}{}, nil),
		custom("EgressPreset", "custom-preset", map[string]interface{}{}, nil),
	)
	p, err := loadSource(t).Plan(context.Background(), cluster, Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := "AgentInstance/other,AgentTemplate/mine,AgentWebhook/hook-two,ConfigMap/agenthive-skill-y,EgressPreset/custom-preset,Secret/credential-x"
	if p.Empty || strings.Join(p.Found, ",") != want {
		t.Fatalf("empty=%v found=%s", p.Empty, strings.Join(p.Found, ","))
	}
}

func TestLoadKeepsIntegersAndWebhookSecrets(t *testing.T) {
	b := loadSource(t)
	var sawSecret bool
	for _, obj := range b.Objects {
		switch {
		case obj.GetKind() == "AgentInstance" && obj.GetName() == "aconnect":
			v, found, err := unstructured.NestedInt64(obj.Object, "spec", "cpuMillis")
			if err != nil || !found || v != 1500 {
				t.Errorf("cpuMillis = %v found=%v err=%v", v, found, err)
			}
		case obj.GetKind() == "Secret" && obj.GetName() == "hook-one":
			sawSecret = true
		}
	}
	if !sawSecret {
		t.Error("webhook signing Secret not loaded")
	}
}

func assertNoSecretValues(t *testing.T, v interface{}) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range fixtureSecretValues {
		if bytes.Contains(data, []byte(value)) {
			t.Errorf("secret value %q appears in %s", value, data)
		}
	}
}
