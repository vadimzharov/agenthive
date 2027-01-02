package backup

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"
)

const testPassphrase = "this is a sufficiently long test passphrase"

func TestValidateCRDRegistryCoverage(t *testing.T) {
	if err := ValidateCRDs(filepath.Join("..", "..", "charts", "agenthive", "templates", "crds")); err != nil {
		t.Fatal(err)
	}
}

func TestAgentInstanceStatusRegistryIsExhaustive(t *testing.T) {
	path := filepath.Join("..", "..", "charts", "agenthive", "templates", "crds", "agenthive.io_agentinstances.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]interface{}
	if err := yaml.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	spec := document["spec"].(map[string]interface{})
	versions := spec["versions"].([]interface{})
	version := versions[0].(map[string]interface{})
	schema := version["schema"].(map[string]interface{})["openAPIV3Schema"].(map[string]interface{})
	status := schema["properties"].(map[string]interface{})["status"].(map[string]interface{})
	properties := status["properties"].(map[string]interface{})
	keep := map[string]bool{}
	for _, field := range Registry[0].StatusFields {
		keep[field] = true
	}
	observedAgain := map[string]bool{}
	for _, field := range []string{"activeTask", "capabilities", "conditions", "egressProxyApplied", "hostConflicts", "lastRestart", "lastRunAgentImage", "message", "observedGeneration", "observedRequest", "phase", "provisioning", "reconcileError", "replacedStuckPods", "steps", "stepsRequest", "taskPod", "workloadMessage", "workloadPhase"} {
		observedAgain[field] = true
	}
	for field := range properties {
		if !keep[field] && !observedAgain[field] {
			t.Errorf("status field %q needs a backup or observed-again decision", field)
		}
	}
	for field := range keep {
		if _, ok := properties[field]; !ok {
			t.Errorf("allowlisted status field %q is absent from CRD", field)
		}
	}
	for field := range observedAgain {
		if _, ok := properties[field]; !ok {
			t.Errorf("observed-again status field %q is absent from CRD", field)
		}
	}
}

func TestCollectAndArchiveRoundTrip(t *testing.T) {
	ctx := context.Background()
	kube, dyn, metadata := fakeClients(t)
	chartSecrets := map[string]bool{"chart-credential": true}
	without, err := Collect(ctx, kube, dyn, metadata, CollectOptions{Namespace: "agenthive", ChartSecretNames: chartSecrets})
	if err != nil {
		t.Fatal(err)
	}
	if len(without.Warnings) != 1 || without.Warnings[0] != "unlisted ConfigMap: unknown-data" {
		t.Fatalf("warnings = %#v", without.Warnings)
	}
	if strings.Join(kinds(without.Objects), ",") != "AgentInstance,AgentDefinition,AgentWebhook,ConfigMap" {
		t.Fatalf("object order = %#v", kinds(without.Objects))
	}
	if without.Counts["Secret"] != 0 {
		t.Fatalf("secret count without option = %d", without.Counts["Secret"])
	}

	with, err := Collect(ctx, kube, dyn, metadata, CollectOptions{Namespace: "agenthive", IncludeSecretValues: true, ChartSecretNames: chartSecrets})
	if err != nil {
		t.Fatal(err)
	}
	archiveBytes := encodeCollection(t, with)
	reader, err := archive.NewReader(bytes.NewReader(archiveBytes), testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	if !reader.Manifest().Includes.SecretValues {
		t.Fatal("manifest doesn't record included secret values")
	}
	entries := map[string][]byte{}
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		entries[header.Name] = data
	}
	if !bytes.Contains(entries["objects/Secret/webhook-one.json"], []byte(base64.StdEncoding.EncodeToString([]byte("webhook-private-value")))) {
		t.Fatal("webhook signing Secret was not archived")
	}
	if !bytes.Contains(entries["objects/Secret/agenthive-key-personal.json"], []byte(base64.StdEncoding.EncodeToString([]byte("digest-private-value")))) {
		t.Fatal("personal API key Secret was not archived")
	}
	if _, exists := entries["objects/Secret/sh.helm.release.v1.agenthive.v1.json"]; exists {
		t.Fatal("Helm release Secret was archived")
	}
	if _, exists := entries["objects/ConfigMap/kube-root-ca.crt.json"]; exists {
		t.Fatal("kube-root-ca.crt was archived")
	}
	if _, exists := entries["objects/Secret/agenthive-key-instance.json"]; exists {
		t.Fatal("instance-scoped API key was archived")
	}
	if !bytes.Contains(entries["objects/AgentInstance/agent-id.json"], []byte(`"auth":"agenthive"`)) {
		t.Fatal("protected capability auth mode was not archived")
	}

	backupPath := filepath.Join(t.TempDir(), "backup.age")
	if err := os.WriteFile(backupPath, archiveBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	passphrasePath := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(passphrasePath, []byte(testPassphrase), 0o600); err != nil {
		t.Fatal(err)
	}
	var inspected bytes.Buffer
	if err := runInspect([]string{"--passphrase-file", passphrasePath, backupPath}, &inspected, io.Discard); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(inspected.Bytes(), []byte("webhook-private-value")) || bytes.Contains(inspected.Bytes(), []byte("digest-private-value")) || bytes.Contains(inspected.Bytes(), []byte(base64.StdEncoding.EncodeToString([]byte("webhook-private-value")))) {
		t.Fatalf("inspect printed secret values: %s", inspected.String())
	}
	if !strings.Contains(inspected.String(), `"AgentInstance": 1`) {
		t.Fatalf("inspect omitted per-kind counts: %s", inspected.String())
	}
}

func TestCollectExcludesSecretsWithoutOptionAndWarnsOnUnknownConfigMap(t *testing.T) {
	kube, dyn, metadata := fakeClients(t)
	collection, err := Collect(context.Background(), kube, dyn, metadata, CollectOptions{Namespace: "agenthive", ChartSecretNames: map[string]bool{"chart-credential": true}})
	if err != nil {
		t.Fatal(err)
	}
	if collection.Counts["Secret"] != 0 {
		t.Fatalf("included Secret values by default: %#v", collection.Counts)
	}
	for _, warning := range collection.Warnings {
		if strings.Contains(warning, "helm-release") || strings.Contains(warning, "kube-root-ca.crt") || strings.Contains(warning, "chart-credential") {
			t.Fatalf("excluded object appeared as warning: %s", warning)
		}
	}
	if got := collection.Warnings; len(got) != 1 || !strings.Contains(got[0], "unknown-data") {
		t.Fatalf("warnings = %#v", got)
	}
	for _, action := range kube.Actions() {
		if action.GetVerb() == "get" && action.GetResource().Resource == "secrets" {
			t.Fatal("Secret values were fetched without IncludeSecretValues")
		}
	}
}

func TestBrokenReferencesAreManifestWarnings(t *testing.T) {
	instance := testCustomObject("AgentInstance", map[string]interface{}{"spec": map[string]interface{}{
		"agentType":       "missing-definition",
		"parentId":        "missing-parent",
		"sshCredentialId": "missing-credential",
		"egressPresets":   []interface{}{"missing-preset"},
	}})
	warnings := brokenReferences([]*unstructured.Unstructured{instance})
	if len(warnings) != 4 {
		t.Fatalf("warnings = %#v", warnings)
	}
	for _, expected := range []string{"AgentDefinition/missing-definition", "AgentInstance/missing-parent", "ConfigMap/credential-missing-credential", "EgressPreset/missing-preset"} {
		found := false
		for _, warning := range warnings {
			if strings.Contains(warning, expected) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing warning for %s in %#v", expected, warnings)
		}
	}
}

func TestChartSecretNamesComeFromDeployment(t *testing.T) {
	ctx := context.Background()
	deployment := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "agenthive", Namespace: "agenthive"}, Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
		ImagePullSecrets: []corev1.LocalObjectReference{{Name: "image-pull"}},
		Containers: []corev1.Container{{Name: "agenthive", Env: []corev1.EnvVar{
			{Name: "AGENTHIVE_AUTH_MODE", Value: "oidc"},
			{Name: "AGENTHIVE_LOCAL_USERS_SECRET", Value: "custom-users"},
			{Name: "AGENTHIVE_PROXY_SHARED_SECRET_EXISTING_SECRET", Value: "proxy-secret"},
			{Name: "AGENTHIVE_INTERNAL_TLS_CA_FROM", Value: "secret:internal-ca"},
		}}},
		Volumes: []corev1.Volume{{Name: "oidc", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: "oidc-client"}}}},
	}}}}
	kube := k8sfake.NewSimpleClientset(deployment)
	names, err := ChartSecretNames(ctx, kube, "agenthive", "agenthive")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"image-pull", "proxy-secret", "internal-ca", "oidc-client"} {
		if !names[name] {
			t.Errorf("chart Secret %q was not discovered", name)
		}
	}
	if names["custom-users"] {
		t.Fatal("local users Secret was classified as a chart-only Secret")
	}
	localUsers, err := ChartLocalUsersSecret(ctx, kube, "agenthive", "agenthive")
	if err != nil {
		t.Fatal(err)
	}
	if localUsers != "custom-users" {
		t.Fatalf("local users Secret = %q", localUsers)
	}
	mode, err := ChartAuthMode(ctx, kube, "agenthive", "agenthive")
	if err != nil {
		t.Fatal(err)
	}
	if mode != "oidc" {
		t.Fatalf("auth mode = %q", mode)
	}
}

func fakeClients(t *testing.T) (*k8sfake.Clientset, *dynamicfake.FakeDynamicClient, SecretMetadataLister) {
	t.Helper()
	configMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "agent-settings", Namespace: "agenthive"}, Data: map[string]string{"setting": "enabled"}}
	rootCA := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "kube-root-ca.crt", Namespace: "agenthive"}, Data: map[string]string{"ca.crt": "root"}}
	unknown := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "unknown-data", Namespace: "agenthive"}, Data: map[string]string{"other": "value"}}
	secrets := []*corev1.Secret{
		{ObjectMeta: metav1.ObjectMeta{Name: "webhook-one", Namespace: "agenthive"}, Data: map[string][]byte{"secret": []byte("webhook-private-value")}},
		{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-key-personal", Namespace: "agenthive"}, Data: map[string][]byte{"digest": []byte("digest-private-value")}},
		{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-key-instance", Namespace: "agenthive", Annotations: map[string]string{"agenthive.io/scope": "instance"}}, Data: map[string][]byte{"digest": []byte("instance-key-value")}},
		{ObjectMeta: metav1.ObjectMeta{Name: "sh.helm.release.v1.agenthive.v1", Namespace: "agenthive"}, Data: map[string][]byte{"release": []byte("helm")}},
		{ObjectMeta: metav1.ObjectMeta{Name: "chart-credential", Namespace: "agenthive"}, Data: map[string][]byte{"secret": []byte("chart")}},
	}
	objects := []runtime.Object{configMap, rootCA, unknown}
	for _, secret := range secrets {
		objects = append(objects, secret)
	}
	kube := k8sfake.NewSimpleClientset(objects...)
	metadata := fakeSecretMetadataLister{}
	for _, secret := range secrets {
		metadata = append(metadata, metav1.PartialObjectMetadata{ObjectMeta: secret.ObjectMeta})
	}
	agent := testCustomObject("AgentInstance", map[string]interface{}{"spec": map[string]interface{}{"name": "example", "agentType": "claude", "capabilities": map[string]interface{}{"web-share": map[string]interface{}{"share": map[string]interface{}{"external": true, "auth": "agenthive"}}}}, "status": map[string]interface{}{"phase": "Running", "tasks": []interface{}{}, "activeTask": map[string]interface{}{"id": "drop"}}})
	definition := testCustomObject("AgentDefinition", map[string]interface{}{"spec": map[string]interface{}{"name": "Claude"}})
	webhook := testCustomObject("AgentWebhook", map[string]interface{}{"spec": map[string]interface{}{"name": "Webhook"}})
	resource := map[schema.GroupVersionResource]string{
		{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentinstances"}:    "AgentInstanceList",
		{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentdefinitions"}:  "AgentDefinitionList",
		{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentwebhooks"}:     "AgentWebhookList",
		{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentcapabilities"}: "AgentCapabilityList",
		{Group: "agenthive.io", Version: "v1alpha1", Resource: "agenttemplates"}:    "AgentTemplateList",
		{Group: "agenthive.io", Version: "v1alpha1", Resource: "egresspresets"}:     "EgressPresetList",
		{Group: "agenthive.io", Version: "v1alpha1", Resource: "teams"}:             "TeamList",
	}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), resource, agent, definition, webhook)
	return kube, dyn, metadata
}

type fakeSecretMetadataLister []metav1.PartialObjectMetadata

func (l fakeSecretMetadataLister) ListSecretMetadata(context.Context, string) (*metav1.PartialObjectMetadataList, error) {
	return &metav1.PartialObjectMetadataList{Items: append([]metav1.PartialObjectMetadata(nil), l...)}, nil
}

func testCustomObject(kind string, object map[string]interface{}) *unstructured.Unstructured {
	metadata, _ := object["metadata"].(map[string]interface{})
	if metadata == nil {
		metadata = map[string]interface{}{}
		object["metadata"] = metadata
	}
	metadata["name"] = map[string]string{"AgentInstance": "agent-id", "AgentDefinition": "claude", "AgentWebhook": "webhook-one"}[kind]
	metadata["namespace"] = "agenthive"
	object["apiVersion"] = "agenthive.io/v1alpha1"
	object["kind"] = kind
	return &unstructured.Unstructured{Object: object}
}

func kinds(objects []*unstructured.Unstructured) []string {
	result := make([]string, 0, len(objects))
	for _, object := range objects {
		result = append(result, object.GetKind())
	}
	return result
}

func encodeCollection(t *testing.T, collection *Collection) []byte {
	t.Helper()
	var output bytes.Buffer
	writer, err := archive.NewWriter(&output, testPassphrase, archive.Manifest{Kind: archive.KindControlPlane, Namespace: "agenthive", Includes: &archive.Includes{SecretValues: true}, Counts: collection.Counts, Warnings: collection.Warnings})
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range collection.Objects {
		if err := writer.AddJSON("objects/"+object.GetKind()+"/"+object.GetName()+".json", object.Object); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestChatSecretIsGeneratedAgain(t *testing.T) {
	entry, ok := Match("Secret", "agenthive-chat")
	if !ok || entry.Decision != LeftOut || entry.Reason != "generated again" {
		t.Fatalf("chat Secret backup entry=%+v found=%v", entry, ok)
	}
}
