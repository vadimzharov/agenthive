package instances

import (
	"context"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestMigrateLegacyAgentDefaults(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	defs := ctrlfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(ctx, defs, storeTestNS); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: storeTestNS}, Data: map[string]string{
		"opencode.repository": "example/agent", "opencode.tag": "v9", "opencode.resources.requestsCpu": "1",
		"global.storageClassName": "keep",
	}})
	settings := NewAgentSettingsStore(kube, storeTestNS)
	settings.SetDefinitionClient(defs)
	if err := settings.MigrateLegacyAgentDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	var d v1alpha1.AgentDefinition
	if err := defs.Get(ctx, types.NamespacedName{Namespace: storeTestNS, Name: "opencode"}, &d); err != nil {
		t.Fatal(err)
	}
	if d.Spec.Install.Image != "example/agent:v9" {
		t.Fatalf("migrated image = %q", d.Spec.Install.Image)
	}
	if !d.Status.VersionPinnedByAdmin {
		t.Fatal("migrated image should be marked pinned")
	}
	gotCPU := d.Spec.Resources.Requests[corev1.ResourceCPU]
	if got := gotCPU.String(); got != "1" {
		t.Fatalf("cpu = %q", got)
	}
	cm, err := kube.CoreV1().ConfigMaps(storeTestNS).Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Data[agentDefaultsMigratedKey] != "true" || cm.Data["global.storageClassName"] != "keep" {
		t.Fatalf("marker/unrelated key not preserved: %#v", cm.Data)
	}
	if _, ok := cm.Data["opencode.repository"]; ok {
		t.Fatal("legacy image key remains")
	}
	if err := settings.MigrateLegacyAgentDefaults(ctx); err != nil {
		t.Fatal(err)
	}
}
