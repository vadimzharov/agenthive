package instances

import (
	"context"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestPullCredentialsFor(t *testing.T) {
	spec := StoredSpec{
		ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", WorkloadName: "hive-bcdfghjklmnp",
		ToolsImageRepository: "tools", ToolsImageTag: "v1", BuildkitEnabled: true,
		BrowserEnabled: true, BrowserHeadlessEnabled: true,
	}
	inputs := renderInputs{
		agentPullCredential:      "same",
		runtimeImage:             RuntimeImage{PullCredential: "runtime"},
		toolboxPullCredentials:   map[string]string{"tools:v1": "same"},
		harness:                  HarnessCapabilityImages{BuildkitPullCredential: "build", BrowserPullCredential: "browser", BrowserHeadlessPullCredential: "headless"},
		extensionPullCredentials: map[string]string{"hive-bcdfghjklmnp-share": "extension"},
	}
	got := pullCredentialsFor(spec, inputs)
	want := map[string][]string{
		spec.Namespace:            {"browser", "headless", "runtime", "same"},
		spec.buildNamespace():     {"build"},
		"hive-bcdfghjklmnp-share": {"extension"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pullCredentialsFor() = %#v, want %#v", got, want)
	}
	noPull := pullCredentialsFor(spec, renderInputs{})
	if len(noPull) != 0 {
		t.Fatalf("empty inputs produced credential namespaces: %#v", noPull)
	}
}

func TestPullSecretNameStaysDNS1123Length(t *testing.T) {
	name := pullSecretName("release-with-a-long-name-that-is-nearly-the-dns-limit", "credential-with-a-long-id-that-exceeds-the-limit")
	if len(name) > 63 || name[len(name)-1] == '-' {
		t.Fatalf("pull Secret name %q has invalid length or suffix", name)
	}
}

func TestBuildValuesExposePullSecretNamesOnlyWhenNeeded(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	spec := StoredSpec{
		ID: "bcdfghjklmnp", Name: "agent", Namespace: "hive-bcdfghjklmnp", WorkloadName: "hive-bcdfghjklmnp",
		ToolsImageRepository: "tools", ToolsImageTag: "v1", AgentType: AgentOpenCode, BuildkitEnabled: true,
	}
	inputs := renderInputs{
		runtimeImage:           RuntimeImage{Repository: "runtime", Tag: "v1"},
		toolboxPullCredentials: map[string]string{"tools:v1": "cred1"},
		harness:                HarnessCapabilityImages{BuildkitPullCredential: "buildcred"},
	}
	values, err := p.buildValues(context.Background(), spec, inputs, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := values["imagePullSecrets"]; !reflect.DeepEqual(got, []map[string]string{{"name": pullSecretName(spec.releaseName(), "cred1")}}) {
		t.Fatalf("imagePullSecrets = %#v", got)
	}
	buildkit := values["buildkit"].(map[string]interface{})
	if got := buildkit["imagePullSecrets"]; !reflect.DeepEqual(got, []map[string]string{{"name": pullSecretName(spec.releaseName(), "buildcred")}}) {
		t.Fatalf("buildkit.imagePullSecrets = %#v", got)
	}
	values, err = p.buildValues(context.Background(), spec, renderInputs{runtimeImage: inputs.runtimeImage}, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := values["imagePullSecrets"]; exists {
		t.Fatal("empty pull credentials changed rendered values")
	}
}

func TestApplyPullCredentialCopiesRefreshAndRemove(t *testing.T) {
	ctx := context.Background()
	ns := "hive-bcdfghjklmnp"
	name := pullSecretName(ns, "cred1")
	old := "{\"auths\":{\"registry.example\":{\"auth\":\"old\"}}}"
	reader := &testCredentialReader{dockerConfig: old}
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: map[string]string{managedByLabel: managedByValue, instanceIDLabel: "bcdfghjklmnp"}}})
	p := &Provisioner{k8s: client, creds: reader}
	spec := StoredSpec{ID: "bcdfghjklmnp", Namespace: ns, WorkloadName: ns}
	if err := p.applyPullCredentialCopies(ctx, spec, map[string][]string{ns: {"cred1"}}); err != nil {
		t.Fatal(err)
	}
	secret, err := client.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if secret.Type != corev1.SecretTypeDockerConfigJson || string(secret.Data[corev1.DockerConfigJsonKey]) != old || secret.Labels[pullCredentialLabel] != "cred1" {
		t.Fatalf("unexpected pull Secret metadata or data")
	}
	reader.dockerConfig = "{\"auths\":{\"registry.example\":{\"auth\":\"new\"}}}"
	if failed := p.SyncRegistryPullCredential(ctx, "cred1"); len(failed) != 0 {
		t.Fatalf("SyncRegistryPullCredential failures: %v", failed)
	}
	secret, err = client.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil || string(secret.Data[corev1.DockerConfigJsonKey]) != reader.dockerConfig {
		t.Fatalf("refreshed pull Secret = %#v, err %v", secret, err)
	}
	if err := p.applyPullCredentialCopies(ctx, spec, map[string][]string{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{}); err == nil {
		t.Fatal("detached pull credential Secret was not removed")
	}
}

func TestNoPullCredentialsLeaveSecretsAlone(t *testing.T) {
	ctx := context.Background()
	const ns = "hive-bcdfghjklmnp"
	unrelated := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Namespace: ns}}
	client := fake.NewSimpleClientset(unrelated)
	p := &Provisioner{k8s: client}
	spec := StoredSpec{ID: "bcdfghjklmnp", Namespace: ns, WorkloadName: ns}
	if err := p.applyPullCredentialCopies(ctx, spec, map[string][]string{}); err != nil {
		t.Fatal(err)
	}
	secrets, err := client.CoreV1().Secrets(ns).List(ctx, metav1.ListOptions{})
	if err != nil || len(secrets.Items) != 1 || secrets.Items[0].Name != unrelated.Name {
		t.Fatalf("Secrets after empty pull credential apply = %#v, err %v", secrets.Items, err)
	}
}
