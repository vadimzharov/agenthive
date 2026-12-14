package instances

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestPullCredentialsFor(t *testing.T) {
	base := StoredSpec{
		ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", WorkloadName: "hive-bcdfghjklmnp",
		AgentType: AgentClaude, ToolsImageRepository: "tools", ToolsImageTag: "v1", BuildkitEnabled: true,
		BrowserEnabled: true, BrowserHeadlessEnabled: true,
		Capabilities: map[string]json.RawMessage{"registry": json.RawMessage(`{}`), "code-server": json.RawMessage(`{}`)},
	}
	inputs := renderInputs{
		agentPullCredential:      "same",
		agentDefinitionSettings:  map[string]AgentDefinitionSettings{string(AgentClaude): {Image: &AgentDefinitionImage{CredentialID: "agent-image"}}},
		runtimeImage:             RuntimeImage{PullCredential: "runtime"},
		toolboxPullCredentials:   map[string]string{"tools:v1": "same"},
		harness:                  HarnessCapabilityImages{BuildkitPullCredential: "build", BrowserPullCredential: "browser", BrowserHeadlessPullCredential: "headless", RegistryPullCredential: "registry", CodeServerPullCredential: "code-server"},
		extensionPullCredentials: map[string][]string{"hive-bcdfghjklmnp-share": {"extension"}},
	}
	cases := []struct {
		name   string
		spec   StoredSpec
		inputs renderInputs
		want   map[string][]string
	}{
		{
			name:   "all enabled images deduplicate and sort",
			spec:   base,
			inputs: inputs,
			want: map[string][]string{
				base.Namespace:               {"agent-image", "browser", "code-server", "headless", "runtime", "same"},
				base.buildNamespace():        {"build"},
				"hive-bcdfghjklmnp-registry": {"registry"},
				"hive-bcdfghjklmnp-share":    {"extension"},
			},
		},
		{
			name:   "disabled images are excluded",
			spec:   StoredSpec{ID: base.ID, Namespace: base.Namespace, WorkloadName: base.WorkloadName, ToolboxDisabled: true},
			inputs: renderInputs{runtimeImage: inputs.runtimeImage, extensionPullCredentials: map[string][]string{}},
			want:   map[string][]string{base.Namespace: {"runtime"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pullCredentialsFor(tc.spec, tc.inputs)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("pullCredentialsFor() = %#v, want %#v", got, tc.want)
			}
		})
	}
	if noPull := pullCredentialsFor(base, renderInputs{}); len(noPull) != 0 {
		t.Fatalf("empty inputs produced credential namespaces: %#v", noPull)
	}
}

func TestPullCredentialsFollowPodNamespace(t *testing.T) {
	const ns = "hive-bcdfghjklmnp"
	for _, tc := range []struct {
		name   string
		inputs renderInputs
		want   string
	}{
		{name: "code-server pod addition", inputs: renderInputs{harness: HarnessCapabilityImages{CodeServerPullCredential: "code"}}, want: ns},
		{name: "OCI chart extension", inputs: renderInputs{extensionPullCredentials: map[string][]string{ns + "-registry": {"registry"}}}, want: ns + "-registry"},
		{name: "agent pod extension", inputs: renderInputs{extensionPullCredentials: map[string][]string{ns: {"addition"}}}, want: ns},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := StoredSpec{ID: "bcdfghjklmnp", Namespace: ns, Capabilities: map[string]json.RawMessage{"code-server": json.RawMessage(`{}`)}}
			if tc.name == "OCI chart extension" {
				spec.Capabilities["registry"] = json.RawMessage(`{}`)
			}
			got := pullCredentialsFor(spec, tc.inputs)
			found := false
			for _, ids := range got {
				for _, id := range ids {
					if id == "code" || id == "registry" || id == "addition" {
						found = true
					}
				}
			}
			if !found || len(got[tc.want]) == 0 {
				t.Fatalf("pull credentials = %#v, expected credential in %q", got, tc.want)
			}
		})
	}
}

func TestPullCredentialsForMultiplePodAdditionExtensions(t *testing.T) {
	const ns = "hive-bcdfghjklmnp"
	spec := StoredSpec{Namespace: ns}
	inputs := renderInputs{extensionPullCredentials: map[string][]string{ns: {"share", "code-server", "share"}}}
	got := pullCredentialsFor(spec, inputs)
	want := map[string][]string{ns: {"code-server", "share"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pullCredentialsFor() = %#v, want %#v", got, want)
	}
}

func TestRejectPerAgentPullCredentials(t *testing.T) {
	err := rejectPerAgentPullCredentials(map[string]json.RawMessage{
		"web-share": json.RawMessage(`{"image":{"pullCredential":"credential-id"}}`),
	})
	if err == nil || err.Error() != "pull credentials are set by admins on the Harness page" {
		t.Fatalf("rejectPerAgentPullCredentials() = %v, want admin-only setting error", err)
	}
	if err := rejectPerAgentPullCredentials(map[string]json.RawMessage{
		"web-share": json.RawMessage(`{"image":{"repository":"example/image"}}`),
	}); err != nil {
		t.Fatalf("ordinary image settings rejected: %v", err)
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

func TestBuildValuesApplyDefinitionImageOverrideAndPullCredential(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	spec := StoredSpec{
		ID: "bcdfghjklmnp", Name: "agent", Namespace: "hive-bcdfghjklmnp", WorkloadName: "hive-bcdfghjklmnp",
		AgentType: AgentClaude, ImageRepository: "node", ImageTag: "22-alpine", Mode: "persistent",
	}
	inputs := renderInputs{
		runtimeImage: RuntimeImage{Repository: "runtime", Tag: "v1"},
		agentDefinitionSettings: map[string]AgentDefinitionSettings{
			string(AgentClaude): {Image: &AgentDefinitionImage{Reference: "registry.example:5000/team/claude@sha256:abcdef", CredentialID: "image-pull"}},
		},
	}
	values, err := p.buildValues(context.Background(), spec, inputs, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	image := values["image"].(map[string]interface{})
	if image["repository"] != "registry.example:5000/team/claude" || image["tag"] != "" || image["digest"] != "sha256:abcdef" {
		t.Fatalf("rendered image = %#v", image)
	}
	wantPullSecret := []map[string]string{{"name": pullSecretName(spec.releaseName(), "image-pull")}}
	if got := values["imagePullSecrets"]; !reflect.DeepEqual(got, wantPullSecret) {
		t.Fatalf("imagePullSecrets = %#v, want %#v", got, wantPullSecret)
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
	if err := p.applyPullCredentialCopies(ctx, spec, renderInputs{}, map[string][]string{ns: {"cred1"}}); err != nil {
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
	if err := p.applyPullCredentialCopies(ctx, spec, renderInputs{}, map[string][]string{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{}); err == nil {
		t.Fatal("detached pull credential Secret was not removed")
	}
}

func TestFirstApplyCreatesExtensionNamespaceBeforePullSecret(t *testing.T) {
	ctx := context.Background()
	const ns = "hive-bcdfghjklmnp"
	p, _, capID := seededChartProvisioner(t)
	p.k8s = p.agentSettings.client
	p.creds = &testCredentialReader{}
	if _, err := p.k8s.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: map[string]string{managedByLabel: managedByValue, instanceIDLabel: "bcdfghjklmnp"}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	spec := StoredSpec{ID: "bcdfghjklmnp", Namespace: ns, WorkloadName: ns, Capabilities: map[string]json.RawMessage{capID: json.RawMessage(`{}`)}}
	if err := p.applyCapabilityNamespaces(ctx, spec, true); err != nil {
		t.Fatalf("creating capability namespace on first apply: %v", err)
	}
	capNamespace := capabilityNamespaceName(ns, "code")
	if err := p.applyPullCredentialCopies(ctx, spec, renderInputs{}, map[string][]string{capNamespace: {"cred1"}}); err != nil {
		t.Fatalf("copying extension credential after capability namespace step: %v", err)
	}
	if _, err := p.k8s.CoreV1().Secrets(capNamespace).Get(ctx, pullSecretName(spec.releaseName(), "cred1"), metav1.GetOptions{}); err != nil {
		t.Fatalf("extension pull Secret was not written after namespace creation: %v", err)
	}
}

type missingPullCredentialReader struct{ testCredentialReader }

func (missingPullCredentialReader) MergedDockerConfigJSON(context.Context, []string) (string, error) {
	return "", errors.New("credential not found")
}

func TestMissingPullCredentialErrorNamesSetting(t *testing.T) {
	const ns = "hive-bcdfghjklmnp"
	p := &Provisioner{k8s: fake.NewSimpleClientset(), creds: &missingPullCredentialReader{}}
	spec := StoredSpec{ID: "bcdfghjklmnp", Namespace: ns, WorkloadName: ns}
	inputs := renderInputs{runtimeImage: RuntimeImage{PullCredential: "missing"}}
	err := p.applyPullCredentialCopies(context.Background(), spec, inputs, map[string][]string{ns: {"missing"}})
	if err == nil || !strings.Contains(err.Error(), "agent-runtime image") || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing credential error = %v", err)
	}
}

func TestNoPullCredentialsLeaveSecretsAlone(t *testing.T) {
	ctx := context.Background()
	const ns = "hive-bcdfghjklmnp"
	unrelated := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Namespace: ns}}
	client := fake.NewSimpleClientset(unrelated)
	p := &Provisioner{k8s: client}
	spec := StoredSpec{ID: "bcdfghjklmnp", Namespace: ns, WorkloadName: ns}
	if err := p.applyPullCredentialCopies(ctx, spec, renderInputs{}, map[string][]string{}); err != nil {
		t.Fatal(err)
	}
	secrets, err := client.CoreV1().Secrets(ns).List(ctx, metav1.ListOptions{})
	if err != nil || len(secrets.Items) != 1 || secrets.Items[0].Name != unrelated.Name {
		t.Fatalf("Secrets after empty pull credential apply = %#v, err %v", secrets.Items, err)
	}
}

func TestApplyCredentialsWithNoPullCredentialsNeverMutatesPullSecrets(t *testing.T) {
	ctx := context.Background()
	const ns = "hive-bcdfghjklmnp"
	client := fake.NewSimpleClientset()
	p := &Provisioner{k8s: client, creds: &testCredentialReader{}}
	spec := StoredSpec{ID: "bcdfghjklmnp", Namespace: ns, WorkloadName: ns}
	if err := p.applyCredentials(ctx, spec); err != nil {
		t.Fatal(err)
	}
	for _, action := range client.Actions() {
		if action.GetResource().Resource != "secrets" {
			continue
		}
		var name string
		switch typed := action.(type) {
		case ktesting.CreateAction:
			name = typed.GetObject().(*corev1.Secret).Name
		case ktesting.UpdateAction:
			name = typed.GetObject().(*corev1.Secret).Name
		case ktesting.DeleteAction:
			name = typed.GetName()
		}
		if strings.Contains(name, "-pull-") {
			t.Fatalf("no-pull apply touched pull Secret %q via %s", name, action.GetVerb())
		}
	}
}
