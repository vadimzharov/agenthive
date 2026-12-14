package instances

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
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
		"claude.repository":       "example/claude",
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
	var claude v1alpha1.AgentDefinition
	if err := defs.Get(ctx, types.NamespacedName{Namespace: storeTestNS, Name: "claude"}, &claude); err != nil {
		t.Fatal(err)
	}
	canonical, _ := agentseeds.CanonicalSeed("claude")
	seedImage := canonical.Spec.Install.Image
	if canonical.Spec.Install.NPM != nil {
		seedImage = canonical.Spec.Install.BaseImage
	}
	seedTag := seedImage[strings.LastIndex(seedImage, ":")+1:]
	actual := claude.Spec.Install.Image
	if claude.Spec.Install.NPM != nil {
		actual = claude.Spec.Install.BaseImage
	}
	if actual != "example/claude:"+seedTag {
		t.Fatalf("repository migration did not preserve tag: %q", actual)
	}
	resources, err := settings.GetAgentDefinitionResourceSettings(ctx, "opencode")
	if err != nil || resources.RequestsCPU != "1" {
		t.Fatalf("migrated resource defaults = %+v, err=%v", resources, err)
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

func TestSplitImageTagRegistryPort(t *testing.T) {
	repo, tag := splitImageTag("registry.example:5000/team/agent")
	if repo != "registry.example:5000/team/agent" || tag != "" {
		t.Fatalf("split = %q, %q", repo, tag)
	}
	repo, tag = splitImageTag("registry.example:5000/team/agent:v2")
	if repo != "registry.example:5000/team/agent" || tag != "v2" {
		t.Fatalf("split = %q, %q", repo, tag)
	}
}

func TestEmptyDefaultFieldsRestoreBuiltIns(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	defs := ctrlfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(ctx, defs, storeTestNS); err != nil {
		t.Fatal(err)
	}
	settings := NewAgentSettingsStore(fake.NewSimpleClientset(), storeTestNS)
	settings.SetDefinitionClient(defs)
	if err := settings.Set(ctx, AgentOpenCode, "example/override", "v9"); err != nil {
		t.Fatal(err)
	}
	if err := settings.Set(ctx, AgentOpenCode, "", ""); err != nil {
		t.Fatal(err)
	}
	var d v1alpha1.AgentDefinition
	if err := defs.Get(ctx, types.NamespacedName{Namespace: storeTestNS, Name: string(AgentOpenCode)}, &d); err != nil {
		t.Fatal(err)
	}
	seed, _ := agentseeds.CanonicalSeed(string(AgentOpenCode))
	if d.Spec.Install.Image != seed.Spec.Install.Image || d.Status.VersionPinnedByAdmin || d.Status.Edited {
		t.Fatalf("image/status not reset: %q %+v", d.Spec.Install.Image, d.Status)
	}
	if err := settings.SetResourceDefaults(ctx, AgentOpenCode, "1", "1Gi", "8Gi"); err != nil {
		t.Fatal(err)
	}
	if err := settings.SetResourceDefaults(ctx, AgentOpenCode, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := defs.Get(ctx, types.NamespacedName{Namespace: storeTestNS, Name: string(AgentOpenCode)}, &d); err != nil {
		t.Fatal(err)
	}
	gotCPU, wantCPU := d.Spec.Resources.Requests[corev1.ResourceCPU], seed.Spec.Resources.Requests[corev1.ResourceCPU]
	if gotCPU.String() != wantCPU.String() || d.Status.Edited {
		t.Fatalf("resources/status not reset: %+v %+v", d.Spec.Resources, d.Status)
	}
}

func TestMigrateInvalidLegacyValueAndEqualValues(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	var updates int
	defs := ctrlfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(ctx, defs, storeTestNS); err != nil {
		t.Fatal(err)
	}
	defs = ctrlfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).WithInterceptorFuncs(interceptor.Funcs{Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
		updates++
		return c.Update(ctx, obj, opts...)
	}}).Build()
	if err := agentseeds.SeedDefinitions(ctx, defs, storeTestNS); err != nil {
		t.Fatal(err)
	}
	updates = 0
	seed, _ := agentseeds.CanonicalSeed(string(AgentOpenCode))
	seedCPU := seed.Spec.Resources.Requests[corev1.ResourceCPU]
	cpu := seedCPU.String()
	kube := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: storeTestNS}, Data: map[string]string{"opencode.resources.requestsCpu": cpu, "opencode.resources.limitsMemory": "bad-quantity", "opencode.tag": ""}})
	settings := NewAgentSettingsStore(kube, storeTestNS)
	settings.SetDefinitionClient(defs)
	if err := settings.MigrateLegacyAgentDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	if updates != 0 {
		t.Fatalf("equal values unexpectedly wrote definition %d times", updates)
	}
	cm, _ := kube.CoreV1().ConfigMaps(storeTestNS).Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if cm.Data[agentDefaultsMigratedKey] != "true" {
		t.Fatalf("migration marker missing: %v", cm.Data)
	}
	if _, ok := cm.Data["opencode.resources.limitsMemory"]; ok {
		t.Fatal("invalid legacy key not removed")
	}
	if _, ok := cm.Data["opencode.resources.requestsCpu"]; ok {
		t.Fatal("equal legacy key not removed")
	}
	updates = 0
	if err := settings.MigrateLegacyAgentDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	if updates != 0 {
		t.Fatalf("idempotent migration wrote a definition %d times", updates)
	}
}

func TestMigrationMarkerSkipsAllWrites(t *testing.T) {
	ctx := context.Background()
	var configMapWrites, definitionWrites int
	kube := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: storeTestNS}, Data: map[string]string{agentDefaultsMigratedKey: "true", agentResourceDefaultsMigratedKey: "true"}})
	kube.PrependReactor("update", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		configMapWrites++
		return false, nil, nil
	})
	kube.PrependReactor("create", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		configMapWrites++
		return false, nil, nil
	})
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	defs := ctrlfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).WithInterceptorFuncs(interceptor.Funcs{Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
		definitionWrites++
		return c.Update(ctx, obj, opts...)
	}}).Build()
	settings := NewAgentSettingsStore(kube, storeTestNS)
	settings.SetDefinitionClient(defs)
	if err := settings.MigrateLegacyAgentDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	if configMapWrites != 0 || definitionWrites != 0 {
		t.Fatalf("marker short circuit wrote ConfigMaps=%d definitions=%d", configMapWrites, definitionWrites)
	}
}

func TestMigrateLegacyOverridesTagOnlyAndResourceLimit(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	defs := ctrlfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(ctx, defs, storeTestNS); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: storeTestNS}, Data: map[string]string{"opencode.tag": "v77", "opencode.resources.limitsMemory": "7Gi"}})
	settings := NewAgentSettingsStore(kube, storeTestNS)
	settings.SetDefinitionClient(defs)
	if err := settings.MigrateLegacyAgentDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	var d v1alpha1.AgentDefinition
	if err := defs.Get(ctx, types.NamespacedName{Namespace: storeTestNS, Name: string(AgentOpenCode)}, &d); err != nil {
		t.Fatal(err)
	}
	seed, _ := agentseeds.CanonicalSeed(string(AgentOpenCode))
	_, originalTag := splitImageTag(seed.Spec.Install.Image)
	if !strings.HasSuffix(d.Spec.Install.Image, ":v77") || originalTag == "v77" {
		t.Fatalf("tag-only migration = %q", d.Spec.Install.Image)
	}
	resources, err := settings.GetAgentDefinitionResourceSettings(ctx, "opencode")
	if err != nil || resources.LimitsMemory != "7Gi" {
		t.Fatalf("migrated resource defaults = %+v, err=%v", resources, err)
	}
	if got := quantityText(d.Spec.Resources.Limits, corev1.ResourceMemory); got != "2Gi" {
		t.Fatalf("legacy setting modified definition resource block: %q", got)
	}
}

func TestMigrateDefinitionResourcesOnlyWhenOtherwiseUnedited(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	defs := ctrlfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(ctx, defs, storeTestNS); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"opencode", "claude"} {
		var d v1alpha1.AgentDefinition
		if err := defs.Get(ctx, types.NamespacedName{Namespace: storeTestNS, Name: id}, &d); err != nil {
			t.Fatal(err)
		}
		if d.Spec.Resources.Requests == nil {
			d.Spec.Resources.Requests = corev1.ResourceList{}
		}
		q := resource.MustParse("900m")
		if id == "claude" {
			q = resource.MustParse("800m")
			d.Spec.Summary = "operator edit"
			d.Spec.Install.Image = "example.com/custom-agent:v9"
		}
		d.Spec.Resources.Requests[corev1.ResourceCPU] = q
		if err := defs.Update(ctx, &d); err != nil {
			t.Fatal(err)
		}
	}
	settings := NewAgentSettingsStore(fake.NewSimpleClientset(), storeTestNS)
	settings.SetDefinitionClient(defs)
	if err := settings.MigrateLegacyAgentDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	var opencode, claude v1alpha1.AgentDefinition
	if err := defs.Get(ctx, types.NamespacedName{Namespace: storeTestNS, Name: "opencode"}, &opencode); err != nil {
		t.Fatal(err)
	}
	if err := defs.Get(ctx, types.NamespacedName{Namespace: storeTestNS, Name: "claude"}, &claude); err != nil {
		t.Fatal(err)
	}
	seed, _ := agentseeds.CanonicalSeed("opencode")
	if got := quantityText(opencode.Spec.Resources.Requests, corev1.ResourceCPU); got != quantityText(seed.Spec.Resources.Requests, corev1.ResourceCPU) {
		t.Fatalf("opencode resource block not reset: %q", got)
	}
	resources, err := settings.GetAgentDefinitionResourceSettings(ctx, "opencode")
	if err != nil || resources.RequestsCPU != "900m" {
		t.Fatalf("opencode setting=%+v err=%v", resources, err)
	}
	if got := quantityText(claude.Spec.Resources.Requests, corev1.ResourceCPU); got != "800m" || claude.Spec.Summary != "operator edit" || claude.Spec.Install.Image != "example.com/custom-agent:v9" {
		t.Fatalf("edited claude definition was changed: cpu=%q summary=%q image=%q", got, claude.Spec.Summary, claude.Spec.Install.Image)
	}
	resources, err = settings.GetAgentDefinitionResourceSettings(ctx, "claude")
	if err != nil || resources.RequestsCPU != "" {
		t.Fatalf("edited claude resources unexpectedly migrated: %+v err=%v", resources, err)
	}
	if err := settings.MigrateLegacyAgentDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	resources, err = settings.GetAgentDefinitionResourceSettings(ctx, "opencode")
	if err != nil || resources.RequestsCPU != "900m" {
		t.Fatalf("second migration changed setting: %+v err=%v", resources, err)
	}
}

func TestMigrateDefinitionResourcesWhenLegacyMarkerAlreadyExists(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	defs := ctrlfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(ctx, defs, storeTestNS); err != nil {
		t.Fatal(err)
	}
	var claude v1alpha1.AgentDefinition
	if err := defs.Get(ctx, types.NamespacedName{Namespace: storeTestNS, Name: "claude"}, &claude); err != nil {
		t.Fatal(err)
	}
	claude.Spec.Resources.Requests[corev1.ResourceCPU] = resource.MustParse("50m")
	claude.Spec.Resources.Requests[corev1.ResourceMemory] = resource.MustParse("256Mi")
	if err := defs.Update(ctx, &claude); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: storeTestNS},
		Data:       map[string]string{agentDefaultsMigratedKey: "true"},
	})
	settings := NewAgentSettingsStore(kube, storeTestNS)
	settings.SetDefinitionClient(defs)
	if err := settings.MigrateLegacyAgentDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	if err := defs.Get(ctx, types.NamespacedName{Namespace: storeTestNS, Name: "claude"}, &claude); err != nil {
		t.Fatal(err)
	}
	seed, _ := agentseeds.CanonicalSeed("claude")
	if got, want := quantityText(claude.Spec.Resources.Requests, corev1.ResourceCPU), quantityText(seed.Spec.Resources.Requests, corev1.ResourceCPU); got != want {
		t.Fatalf("claude CPU request was not reset to the seed: got %q want %q", got, want)
	}
	resources, err := settings.GetAgentDefinitionResourceSettings(ctx, "claude")
	if err != nil || resources.RequestsCPU != "50m" || resources.RequestsMemory != "256Mi" {
		t.Fatalf("migrated resources=%+v err=%v", resources, err)
	}
	cm, err := kube.CoreV1().ConfigMaps(storeTestNS).Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil || cm.Data[agentResourceDefaultsMigratedKey] != "true" {
		t.Fatalf("resource migration marker missing: cm=%+v err=%v", cm, err)
	}
}

func TestDefinitionUpdateRetriesConflict(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	base := ctrlfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(ctx, base, storeTestNS); err != nil {
		t.Fatal(err)
	}
	var attempts int
	active := false
	defs := ctrlfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).WithInterceptorFuncs(interceptor.Funcs{Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
		if !active {
			return c.Update(ctx, obj, opts...)
		}
		attempts++
		if attempts == 1 {
			return apierrors.NewConflict(schema.GroupResource{Resource: "agentdefinitions"}, obj.GetName(), errors.New("conflict"))
		}
		return c.Update(ctx, obj, opts...)
	}}).Build()
	if err := agentseeds.SeedDefinitions(ctx, defs, storeTestNS); err != nil {
		t.Fatal(err)
	}
	active = true
	attempts = 0
	settings := NewAgentSettingsStore(fake.NewSimpleClientset(), storeTestNS)
	settings.SetDefinitionClient(defs)
	if err := settings.Set(ctx, AgentOpenCode, "example/repo", "v2"); err != nil {
		t.Fatal(err)
	}
	if attempts < 2 {
		t.Fatalf("definition update attempts = %d", attempts)
	}
}
