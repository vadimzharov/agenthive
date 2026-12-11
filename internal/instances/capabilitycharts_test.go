package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/postrender"
	"helm.sh/helm/v3/pkg/release"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"
)

type recordingCapabilityCharts struct {
	calls      []string
	manifest   string
	installErr error
	values     map[string]interface{}
}

func (r *recordingCapabilityCharts) RenderChart(_ context.Context, namespace, name string, _ *chart.Chart, _ map[string]interface{}) (*release.Release, error) {
	r.calls = append(r.calls, "render:"+namespace+":"+name)
	return &release.Release{Manifest: r.manifest}, nil
}

func (r *recordingCapabilityCharts) InstallOrUpgradeChart(_ context.Context, namespace, name string, _ *chart.Chart, values map[string]interface{}, _ postrender.PostRenderer) (*release.Release, error) {
	r.calls = append(r.calls, "install:"+namespace+":"+name)
	r.values = values
	return nil, r.installErr
}

func (r *recordingCapabilityCharts) Uninstall(_ context.Context, namespace, name string) error {
	r.calls = append(r.calls, "uninstall:"+namespace+":"+name)
	return nil
}

func seededChartProvisioner(t *testing.T) (*Provisioner, *recordingCapabilityCharts, string) {
	t.Helper()
	var definition v1alpha1.AgentCapability
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == "code-server" {
			if err := yaml.Unmarshal([]byte(seed.YAML), &definition); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if definition.Name == "" {
		t.Fatal("code-server seed not found")
	}
	definition.Namespace = "agenthive"
	definition.Spec.ShortName = "code"
	definition.Spec.Namespace = &v1alpha1.CapabilityNamespaceSpec{PodSecurity: "restricted"}
	definition.Spec.Chart = &v1alpha1.CapabilityChartSpec{Oci: "builtin://registry", Values: "namespace: {{ .namespace }}\npersistence:\n  size: 10Gi\n"}
	definition.Status.Conditions = append(definition.Status.Conditions, metav1.Condition{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid", LastTransitionTime: metav1.Now(), Message: "valid"})
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	k8sClient := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "agenthive"}})
	client := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(&definition).Build()
	renderer := NewExtensionRenderer(client, definition.Namespace)

	installer := &recordingCapabilityCharts{manifest: "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: registry-data\n"}
	p := &Provisioner{extensionRenderer: renderer, capabilityCharts: installer, agentSettings: NewAgentSettingsStore(k8sClient, "agenthive")}
	return p, installer, definition.Name
}

func TestExtensionPodAdditionPullCredentialUsesAgentNamespace(t *testing.T) {
	ctx := context.Background()
	var definition v1alpha1.AgentCapability
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == "web-share" {
			if err := yaml.Unmarshal([]byte(seed.YAML), &definition); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if definition.Name == "" {
		t.Fatal("web-share seed not found")
	}
	definition.Namespace = "agenthive"
	definition.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid", Message: "valid"}}
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	client := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(&definition).Build()
	k8sClient := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "agenthive"}})
	settings := NewAgentSettingsStore(k8sClient, "agenthive")
	if err := settings.SetExtensionFleetSettings(ctx, "web-share", map[string]string{"image.pullCredential": "share-cred"}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{extensionRenderer: NewExtensionRenderer(client, "agenthive"), agentSettings: settings}
	spec := StoredSpec{ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Capabilities: map[string]json.RawMessage{"web-share": json.RawMessage(`{}`)}}
	got := p.extensionPullCredentials(ctx, spec)
	if !reflect.DeepEqual(got, map[string][]string{spec.Namespace: {"share-cred"}}) {
		t.Fatalf("extensionPullCredentials() = %#v, want agent namespace credential", got)
	}
}

func chartDefinitionForTest(t *testing.T, id string) *v1alpha1.AgentCapability {
	t.Helper()
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID != "code-server" {
			continue
		}
		var definition v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(seed.YAML), &definition); err != nil {
			t.Fatal(err)
		}
		definition.Name = id
		definition.Namespace = "agenthive"
		definition.Spec.ShortName = "code"
		definition.Spec.Namespace = &v1alpha1.CapabilityNamespaceSpec{DeletePolicy: "delete"}
		definition.Spec.Chart = &v1alpha1.CapabilityChartSpec{Oci: "builtin://registry"}
		definition.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid", LastTransitionTime: metav1.Now(), Message: "valid"}}
		return &definition
	}
	t.Fatal("code-server seed not found")
	return nil
}

func TestCapabilityOffUninstallsOrphanChartBeforeNamespaceTeardown(t *testing.T) {
	definition := chartDefinitionForTest(t, "code-server")
	orphan := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-code", Labels: map[string]string{instanceIDLabel: "aaaaaaaa", "agenthive.io/capability": "code-server"}}}
	p, k8s := newCapabilityTestProvisioner(t, orphan)
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	client := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(definition).Build()
	p.extensionRenderer = NewExtensionRenderer(client, "agenthive")
	installer := &recordingCapabilityCharts{}
	p.capabilityCharts = installer
	k8s.PrependReactor("delete", "namespaces", func(action ktesting.Action) (bool, runtime.Object, error) {
		installer.calls = append(installer.calls, "teardown:"+action.(ktesting.DeleteAction).GetName())
		return false, nil, nil
	})
	spec := StoredSpec{ID: "aaaaaaaa", Namespace: "hive-aaaaaaaa"}
	if _, err := p.teardownOrphanCapabilityNamespaces(context.Background(), spec, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"uninstall:hive-aaaaaaaa-code:hive-aaaaaaaa-code", "teardown:hive-aaaaaaaa-code"}
	if len(installer.calls) != len(want) || installer.calls[0] != want[0] || installer.calls[1] != want[1] {
		t.Fatalf("calls = %v, want %v", installer.calls, want)
	}
}

func TestCapabilityChartUninstallPrecedesNamespaceTeardown(t *testing.T) {
	definition := chartDefinitionForTest(t, "code-server")
	cr := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-code", Labels: map[string]string{instanceIDLabel: "aaaaaaaa", "agenthive.io/capability": "code-server"}}}
	p, k8s := newCapabilityTestProvisioner(t, cr)
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	client := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(definition).Build()
	p.extensionRenderer = NewExtensionRenderer(client, "agenthive")
	installer := &recordingCapabilityCharts{}
	p.capabilityCharts = installer
	k8s.PrependReactor("delete", "namespaces", func(action ktesting.Action) (bool, runtime.Object, error) {
		installer.calls = append(installer.calls, "teardown:"+action.(ktesting.DeleteAction).GetName())
		return false, nil, nil
	})
	spec := StoredSpec{ID: "aaaaaaaa", Namespace: "hive-aaaaaaaa", Capabilities: map[string]json.RawMessage{"code-server": json.RawMessage(`{}`)}}
	if _, err := p.teardownCapabilityNamespaces(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	want := []string{"uninstall:hive-aaaaaaaa-code:hive-aaaaaaaa-code", "teardown:hive-aaaaaaaa-code"}
	if len(installer.calls) != len(want) || installer.calls[0] != want[0] || installer.calls[1] != want[1] {
		t.Fatalf("calls = %v, want %v", installer.calls, want)
	}
}

func TestApplyCapabilityChartsRenderBeforeInstall(t *testing.T) {
	p, installer, id := seededChartProvisioner(t)
	spec := StoredSpec{ID: "aaaaaaaa", Name: "agent", Namespace: "hive-aaaaaaaa", Capabilities: map[string]json.RawMessage{id: json.RawMessage(`{}`)}}
	if err := p.applyCapabilityCharts(context.Background(), spec, renderInputs{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"render:hive-aaaaaaaa-code:hive-aaaaaaaa-code", "install:hive-aaaaaaaa-code:hive-aaaaaaaa-code"}
	if len(installer.calls) != len(want) || installer.calls[0] != want[0] || installer.calls[1] != want[1] {
		t.Fatalf("calls = %v, want %v", installer.calls, want)
	}
}

func TestCapabilityChartStepSkippedWithoutCharts(t *testing.T) {
	p, _, id := seededChartProvisioner(t)
	cap, err := p.extensionRenderer.GetCapabilityCR(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	cap.Spec.Chart = nil
	if err := p.extensionRenderer.capClient.Update(context.Background(), cap); err != nil {
		t.Fatal(err)
	}
	spec := StoredSpec{Capabilities: map[string]json.RawMessage{id: json.RawMessage(`{}`)}}
	if items := capabilityChartItems(context.Background(), spec, p.extensionRenderer); len(items) != 0 {
		t.Fatalf("chart items = %v, want none", items)
	}
}

func TestApplyCapabilityChartsValidationFailureSkipsInstall(t *testing.T) {
	p, installer, id := seededChartProvisioner(t)
	installer.manifest = "apiVersion: apps/v1\nkind: DaemonSet\nmetadata:\n  name: forbidden\n"
	spec := StoredSpec{ID: "aaaaaaaa", Name: "agent", Namespace: "hive-aaaaaaaa", Capabilities: map[string]json.RawMessage{id: json.RawMessage(`{}`)}}
	err := p.applyCapabilityCharts(context.Background(), spec, renderInputs{})
	if err == nil || !strings.Contains(err.Error(), id) {
		t.Fatalf("error = %v, want capability id", err)
	}
	if len(installer.calls) != 1 || installer.calls[0][:7] != "render:" {
		t.Fatalf("calls = %v, want render only", installer.calls)
	}
}

// The values template is rendered with the capability's template data and
// parsed as YAML before install.
func TestApplyCapabilityChartsRendersValues(t *testing.T) {
	p, installer, id := seededChartProvisioner(t)
	spec := StoredSpec{ID: "aaaaaaaa", Name: "agent", Namespace: "hive-aaaaaaaa", Capabilities: map[string]json.RawMessage{id: json.RawMessage(`{}`)}}
	if err := p.applyCapabilityCharts(context.Background(), spec, renderInputs{}); err != nil {
		t.Fatal(err)
	}
	if got := installer.values["namespace"]; got != "hive-aaaaaaaa-code" {
		t.Errorf("values.namespace = %v, want the capability namespace", got)
	}
	persistence, _ := installer.values["persistence"].(map[string]interface{})
	if persistence["size"] != "10Gi" {
		t.Errorf("values.persistence = %v, want size 10Gi", installer.values["persistence"])
	}
}

// A release installed while the definition had a chart is uninstalled even
// after the chart was removed from the definition.
func TestTeardownUninstallsChartRemovedFromDefinition(t *testing.T) {
	definition := chartDefinitionForTest(t, "code-server")
	definition.Spec.Chart = nil
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-code", Labels: map[string]string{instanceIDLabel: "aaaaaaaa", "agenthive.io/capability": "code-server"}}}
	p, _ := newCapabilityTestProvisioner(t, ns)
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	p.extensionRenderer = NewExtensionRenderer(fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(definition).Build(), "agenthive")
	installer := &recordingCapabilityCharts{}
	p.capabilityCharts = installer
	spec := StoredSpec{ID: "aaaaaaaa", Namespace: "hive-aaaaaaaa", Capabilities: map[string]json.RawMessage{"code-server": json.RawMessage(`{}`)}}
	if _, err := p.teardownCapabilityNamespaces(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	if len(installer.calls) == 0 || installer.calls[0] != "uninstall:hive-aaaaaaaa-code:hive-aaaaaaaa-code" {
		t.Fatalf("calls = %v, want an uninstall of the capability release", installer.calls)
	}
}

// NewProvisioner without a Helm installer must leave capabilityCharts nil
// (not a typed nil), so chart teardown is a no-op instead of a panic.
func TestNewProvisionerWithoutHelmHasNoChartInstaller(t *testing.T) {
	p := NewProvisioner(fake.NewSimpleClientset(), nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)
	if p.capabilityCharts != nil {
		t.Fatalf("capabilityCharts = %#v, want nil", p.capabilityCharts)
	}
	if err := p.uninstallCapabilityChart(context.Background(), "hive-aaaaaaaa-code"); err != nil {
		t.Fatal(err)
	}
}

func TestCapabilityChartItemResults(t *testing.T) {
	items := []v1alpha1.StepItem{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	got := capabilityChartItemResults(items, fmt.Errorf("capability b: installing chart: boom"))
	if got[0].State != v1alpha1.StepDone || got[1].State != v1alpha1.StepFailed || got[2].State == v1alpha1.StepDone || got[2].State == v1alpha1.StepFailed {
		t.Fatalf("states = %v %v %v, want done, failed, not run", got[0].State, got[1].State, got[2].State)
	}
	for _, item := range capabilityChartItemResults(items, nil) {
		if item.State != v1alpha1.StepDone {
			t.Fatalf("item %s = %v after success, want done", item.Name, item.State)
		}
	}
}

// TestDeepMergeFleetDefaultsRegistryTagOnly: when only image.tag is stored,
// the default image.repository is deep-merged in, so the rendered image
// is "registry:<tag>" (not ":<tag>").
func TestDeepMergeFleetDefaultsRegistryTagOnly(t *testing.T) {
	ctx := context.Background()

	// Build controller-runtime fake client with the real registry seed.
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	var regCap v1alpha1.AgentCapability
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == "registry" {
			if err := yaml.Unmarshal([]byte(seed.YAML), &regCap); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	regCap.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	ctrlClient := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(&regCap).Build()

	// Build k8s fake client with fleet setting: only image.tag.
	k8sClient := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "agenthive"}, Data: map[string]string{
		"capability.registry.image.tag":            "2.8.0",
		"capability.registry.image.pullCredential": "cred1",
	}})
	settings := NewAgentSettingsStore(k8sClient, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	renderer := NewExtensionRenderer(ctrlClient, "agenthive")
	installer := &recordingCapabilityCharts{manifest: "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: registry-data\n"}
	p := &Provisioner{
		extensionRenderer: renderer,
		capabilityCharts:  installer,
		agentSettings:     settings,
	}

	spec := StoredSpec{
		ID:        "aaaaaaaa",
		Name:      "agent",
		Namespace: "hive-aaaaaaaa",
		Capabilities: map[string]json.RawMessage{
			"registry": json.RawMessage(`{}`),
		},
	}
	if err := p.applyCapabilityCharts(ctx, spec, renderInputs{}); err != nil {
		t.Fatal(err)
	}

	// Check that the rendered image has the default repository.
	img, ok := installer.values["image"].(map[string]interface{})
	if !ok {
		t.Fatalf("values.image = %v, want map", installer.values["image"])
	}
	if img["repository"] != "registry" {
		t.Errorf("image.repository = %v, want registry (from default)", img["repository"])
	}
	if img["tag"] != "2.8.0" {
		t.Errorf("image.tag = %v, want 2.8.0 (from stored value)", img["tag"])
	}
	if got := installer.values["imagePullSecrets"]; !reflect.DeepEqual(got, []map[string]string{{"name": pullSecretName(spec.releaseName(), "cred1")}}) {
		t.Errorf("extension imagePullSecrets = %#v", got)
	}
}

// TestDeepMergeFleetDefaultsCodeServerResourcesPartial: when only
// resources.limits.memory is stored, the default requests are deep-merged in.
func TestDeepMergeFleetDefaultsCodeServerResourcesPartial(t *testing.T) {
	ctx := context.Background()

	// Build controller-runtime fake client with the real code-server seed.
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	var csCap v1alpha1.AgentCapability
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == "code-server" {
			if err := yaml.Unmarshal([]byte(seed.YAML), &csCap); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	csCap.Namespace = "agenthive"
	csCap.Spec.Chart = &v1alpha1.CapabilityChartSpec{Oci: "builtin://registry", Values: "resources: {{ .fleet.resources | toJson }}"}
	csCap.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	ctrlClient := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(&csCap).Build()

	// Build k8s fake client with fleet setting: only resources.limits.memory.
	k8sClient := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "agenthive"}, Data: map[string]string{
		"capability.code-server.resources.limits.memory": "2Gi",
	}})
	settings := NewAgentSettingsStore(k8sClient, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	renderer := NewExtensionRenderer(ctrlClient, "agenthive")
	installer := &recordingCapabilityCharts{manifest: "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: registry-data\n"}
	p := &Provisioner{
		extensionRenderer: renderer,
		capabilityCharts:  installer,
		agentSettings:     settings,
	}

	spec := StoredSpec{
		ID:        "aaaaaaaa",
		Name:      "agent",
		Namespace: "hive-aaaaaaaa",
		Capabilities: map[string]json.RawMessage{
			"code-server": json.RawMessage(`{}`),
		},
	}
	if err := p.applyCapabilityCharts(ctx, spec, renderInputs{}); err != nil {
		t.Fatal(err)
	}

	res, ok := installer.values["resources"].(map[string]interface{})
	if !ok {
		t.Fatalf("values.resources = %v, want map", installer.values["resources"])
	}
	// Stored value should be present.
	limits, ok := res["limits"].(map[string]interface{})
	if !ok {
		t.Fatalf("resources.limits = %v, want map", res["limits"])
	}
	if limits["memory"] != "2Gi" {
		t.Errorf("resources.limits.memory = %v, want 2Gi (stored)", limits["memory"])
	}
	// Default requests should be deep-merged in.
	reqs, ok := res["requests"].(map[string]interface{})
	if !ok {
		t.Fatalf("resources.requests = %v, want map (from default)", res["requests"])
	}
	if reqs["cpu"] != "100m" {
		t.Errorf("resources.requests.cpu = %v, want 100m (from default)", reqs["cpu"])
	}
	if reqs["memory"] != "256Mi" {
		t.Errorf("resources.requests.memory = %v, want 256Mi (from default)", reqs["memory"])
	}
}

// TestDeepMergeFleetDefaultsFullyStored: when all values are stored,
// defaults do not override them.
func TestDeepMergeFleetDefaultsFullyStored(t *testing.T) {
	ctx := context.Background()

	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	var regCap v1alpha1.AgentCapability
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == "registry" {
			if err := yaml.Unmarshal([]byte(seed.YAML), &regCap); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	regCap.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	ctrlClient := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(&regCap).Build()

	k8sClient := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "agenthive"}, Data: map[string]string{
		"capability.registry.image.repository":          "myregistry",
		"capability.registry.image.tag":                 "latest",
		"capability.registry.resources.requests.cpu":    "100m",
		"capability.registry.resources.requests.memory": "128Mi",
		"capability.registry.resources.limits.memory":   "1Gi",
	}})
	settings := NewAgentSettingsStore(k8sClient, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	renderer := NewExtensionRenderer(ctrlClient, "agenthive")
	installer := &recordingCapabilityCharts{manifest: "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: registry-data\n"}
	p := &Provisioner{
		extensionRenderer: renderer,
		capabilityCharts:  installer,
		agentSettings:     settings,
	}

	spec := StoredSpec{
		ID:        "aaaaaaaa",
		Name:      "agent",
		Namespace: "hive-aaaaaaaa",
		Capabilities: map[string]json.RawMessage{
			"registry": json.RawMessage(`{}`),
		},
	}
	if err := p.applyCapabilityCharts(ctx, spec, renderInputs{}); err != nil {
		t.Fatal(err)
	}

	img, ok := installer.values["image"].(map[string]interface{})
	if !ok {
		t.Fatalf("values.image = %v, want map", installer.values["image"])
	}
	if img["repository"] != "myregistry" {
		t.Errorf("image.repository = %v, want myregistry (stored)", img["repository"])
	}
	if img["tag"] != "latest" {
		t.Errorf("image.tag = %v, want latest (stored)", img["tag"])
	}

	res, ok := installer.values["resources"].(map[string]interface{})
	if !ok {
		t.Fatalf("values.resources = %v, want map", installer.values["resources"])
	}
	reqs, _ := res["requests"].(map[string]interface{})
	if reqs["cpu"] != "100m" {
		t.Errorf("resources.requests.cpu = %v, want 100m (stored)", reqs["cpu"])
	}
	limits, _ := res["limits"].(map[string]interface{})
	if limits["memory"] != "1Gi" {
		t.Errorf("resources.limits.memory = %v, want 1Gi (stored)", limits["memory"])
	}
}

// TestApplyCapabilityChartsSkipsHardcoded: an agent with the registry plus
// hard-coded capabilities (toolbox, buildkit, browser) installs the
// registry chart and doesn't look up definitions for the hard-coded ones,
// which have none. Found live on k8s-03: Update failed with
// "capability buildkit: loading definition: not found".
func TestApplyCapabilityChartsSkipsHardcoded(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	var regCap v1alpha1.AgentCapability
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == "registry" {
			if err := yaml.Unmarshal([]byte(seed.YAML), &regCap); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	regCap.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	ctrlClient := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(&regCap).Build()
	k8sClient := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "agenthive"}})
	settings := NewAgentSettingsStore(k8sClient, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	installer := &recordingCapabilityCharts{manifest: "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: registry-data\n"}
	p := &Provisioner{extensionRenderer: NewExtensionRenderer(ctrlClient, "agenthive"), capabilityCharts: installer, agentSettings: settings}

	spec := StoredSpec{
		ID:        "aaaaaaaa",
		Name:      "agent",
		Namespace: "hive-aaaaaaaa",
		Capabilities: map[string]json.RawMessage{
			"toolbox":  json.RawMessage(`{"delivery":"copy"}`),
			"buildkit": json.RawMessage(`{}`),
			"browser":  json.RawMessage(`{}`),
			"registry": json.RawMessage(`{}`),
		},
	}
	if err := p.applyCapabilityCharts(ctx, spec, renderInputs{}); err != nil {
		t.Fatalf("applyCapabilityCharts: %v", err)
	}
	installed := 0
	for _, c := range installer.calls {
		if strings.HasPrefix(c, "install:") {
			installed++
			if !strings.Contains(c, "hive-aaaaaaaa-registry") {
				t.Errorf("unexpected install %q", c)
			}
		}
	}
	if installed != 1 {
		t.Errorf("installs = %d (calls %v), want 1 (the registry)", installed, installer.calls)
	}
}

// TestSpecRenderInputsNoFalseUpdate: an agent rendered with its
// capability definition hashes must not look outdated when compared
// through specRenderInputs (what List and Get use). Before the fix List
// compared without the hashes, so every agent with the registry showed
// "Update available: capability registry changed" right after an update
// (found on k8s-03).
func TestSpecRenderInputsNoFalseUpdate(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	var regCap v1alpha1.AgentCapability
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == "registry" {
			if err := yaml.Unmarshal([]byte(seed.YAML), &regCap); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	regCap.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	ctrlClient := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(&regCap).Build()
	k8sClient := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "agenthive"}})
	settings := NewAgentSettingsStore(k8sClient, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	p := &Provisioner{k8s: k8sClient, agentSettings: settings, cfg: DefaultConfig(), extensionRenderer: NewExtensionRenderer(ctrlClient, "agenthive")}

	spec := StoredSpec{
		ID:        "aaaaaaaa",
		Name:      "agent",
		Namespace: "hive-aaaaaaaa",
		AgentType: AgentOpenCode,
		Mode:      "persistent",
		Capabilities: map[string]json.RawMessage{
			"toolbox":  json.RawMessage(`{"delivery":"copy"}`),
			"registry": json.RawMessage(`{}`),
		},
	}
	shared, err := p.loadRenderInputs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rendered := p.specRenderInputs(ctx, spec, shared, nil)
	if rendered.capabilityHashes["registry"] == "" {
		t.Fatalf("no registry definition hash: %v", rendered.capabilityHashes)
	}
	spec.RenderedWithCR = computeRenderedWith(spec, rendered).toCR()

	if got := computeUpdateAvailable(spec, p.specRenderInputs(ctx, spec, shared, nil), nil, ChartHash()); got != nil {
		t.Errorf("update available right after rendering: %v", got.Reasons)
	}
	// The old List behaviour (shared inputs, no per-spec hashes) reports a
	// change: this is what the helper prevents.
	if got := computeUpdateAvailable(spec, shared, nil, ChartHash()); got == nil || !contains(got.Reasons, "capability registry changed") {
		t.Errorf("without per-spec hashes, want \"capability registry changed\", got %v", got)
	}
}
