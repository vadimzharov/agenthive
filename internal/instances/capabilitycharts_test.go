package instances

import (
	"context"
	"encoding/json"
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
}

func (r *recordingCapabilityCharts) RenderChart(_ context.Context, namespace, name string, _ *chart.Chart, _ map[string]interface{}) (*release.Release, error) {
	r.calls = append(r.calls, "render:"+namespace+":"+name)
	return &release.Release{Manifest: r.manifest}, nil
}

func (r *recordingCapabilityCharts) InstallOrUpgradeChart(_ context.Context, namespace, name string, _ *chart.Chart, _ map[string]interface{}, _ postrender.PostRenderer) (*release.Release, error) {
	r.calls = append(r.calls, "install:"+namespace+":"+name)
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
	definition.Spec.Chart = &v1alpha1.CapabilityChartSpec{Oci: "builtin://registry", Values: "persistence:\\n  size: 10Gi"}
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
	if err := p.teardownOrphanCapabilityNamespaces(context.Background(), spec, nil); err != nil {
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
	if err := p.teardownCapabilityNamespaces(context.Background(), spec); err != nil {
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
	if err := p.applyCapabilityCharts(context.Background(), spec); err != nil {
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
	err := p.applyCapabilityCharts(context.Background(), spec)
	if err == nil || !strings.Contains(err.Error(), id) {
		t.Fatalf("error = %v, want capability id", err)
	}
	if len(installer.calls) != 1 || installer.calls[0][:7] != "render:" {
		t.Fatalf("calls = %v, want render only", installer.calls)
	}
}
