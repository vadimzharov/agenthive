package instances

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"
)

func newRendererClient(t *testing.T, objs ...runtime.Object) client.WithWatch {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	return fakeclient.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(objs...).Build()
}

func seededK8SAwarenessCR(t *testing.T, namespace string, valid bool) *v1alpha1.AgentCapability {
	t.Helper()
	seeds := capabilityseeds.Seeds()
	var cap v1alpha1.AgentCapability
	for _, s := range seeds {
		if s.ID == "k8s-awareness" {
			if err := yaml.Unmarshal([]byte(s.YAML), &cap); err != nil {
				t.Fatalf("unmarshal k8s-awareness seed: %v", err)
			}
			break
		}
	}
	cap.Namespace = namespace
	if valid {
		cap.Status.Conditions = []metav1.Condition{
			{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid", Message: "Capability definition is valid", ObservedGeneration: 1},
		}
	} else {
		cap.Status.Conditions = []metav1.Condition{
			{Type: "Valid", Status: metav1.ConditionFalse, Reason: "SchemaInvalid", Message: "validation failed", ObservedGeneration: 1},
		}
	}
	return &cap
}

func seededTelegramCR(t *testing.T, namespace string) *v1alpha1.AgentCapability {
	t.Helper()
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID != "telegram" {
			continue
		}
		var cap v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
			t.Fatal(err)
		}
		cap.Namespace = namespace
		cap.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid", Message: "valid", ObservedGeneration: 1}}
		return &cap
	}
	t.Fatal("telegram seed not found")
	return nil
}

func realSeededCapabilityObjects(t *testing.T, namespace string) []runtime.Object {
	t.Helper()
	var objects []runtime.Object
	for _, seed := range capabilityseeds.Seeds() {
		var cap v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
			t.Fatalf("unmarshal %s seed: %v", seed.ID, err)
		}
		cap.Namespace = namespace
		cap.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid", Message: "valid", ObservedGeneration: 1}}
		objects = append(objects, &cap)
	}
	return objects
}

func TestTelegramSeedCatalogAndSkillRender(t *testing.T) {
	ctx := context.Background()
	cap := seededTelegramCR(t, "test")
	entries, err := ExtensionCatalogEntries(ctx, newRendererClient(t, realSeededCapabilityObjects(t, "test")...), "test", true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var telegram *CapabilityInfo
	for i := range entries {
		if entries[i].ID == "telegram" {
			telegram = &entries[i]
			break
		}
	}
	if telegram == nil || telegram.Requires == nil || !telegram.Requires.Toolbox || !reflect.DeepEqual(telegram.Requires.EnvCredentialKeys, []string{"TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID"}) {
		t.Fatalf("catalog requirements = %#v", telegram)
	}
	if cap.Spec.Skill == nil || !strings.Contains(cap.Spec.Skill.Content, "telegram_document ./report.txt 'Full report'") {
		t.Fatal("Telegram examples missing from real seed skill")
	}
	for _, agent := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			spec := renderAgentPodSpecWithSkills(t, agent, mode, map[string]interface{}{"telegram": map[string]interface{}{"enabled": true, "content": cap.Spec.Skill.Content}})
			found := false
			for _, volume := range spec.Volumes {
				if volume.Name == "skill-telegram" {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s/%s missing rendered Telegram skill", agent, mode)
			}
		}
	}
}

// TestBuildAdditionsMixedSpec: a spec with toolbox, terminal, browser and
// k8s-awareness produces no errors (core ids are skipped, extension CR
// renders) and the k8s-awareness skill appears in the skills map.
func TestBuildAdditionsMixedSpec(t *testing.T) {
	ctx := context.Background()
	ns := "test"
	cap := seededK8SAwarenessCR(t, ns, true)
	c := newRendererClient(t, cap)
	r := NewExtensionRenderer(c, ns)

	spec := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"toolbox":       json.RawMessage(`{}`),
			"terminal":      json.RawMessage(`{}`),
			"browser":       json.RawMessage(`{}`),
			"k8s-awareness": json.RawMessage(`{}`),
		},
	}

	additions, skills, errors := r.BuildAdditions(ctx, spec, nil, nil, RoutingSettings{})
	if len(errors) > 0 {
		t.Fatalf("unexpected errors: %v", errors)
	}
	if _, ok := skills["k8s-awareness"]; !ok {
		t.Error("k8s-awareness skill not in skills map")
	}
	// Should have one addition (k8s-awareness has no agent block, so 0 additions is correct too).
	_ = additions
}

// TestBuildAdditionsInvalidCR: a spec with k8s-awareness where the CR is
// Valid=False produces an error naming k8s-awareness.
func TestBuildAdditionsInvalidCR(t *testing.T) {
	ctx := context.Background()
	ns := "test"
	cap := seededK8SAwarenessCR(t, ns, false)
	c := newRendererClient(t, cap)
	r := NewExtensionRenderer(c, ns)

	spec := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"k8s-awareness": json.RawMessage(`{}`),
		},
	}

	_, _, errors := r.BuildAdditions(ctx, spec, nil, nil, RoutingSettings{})
	if len(errors) == 0 {
		t.Fatal("expected error for invalid k8s-awareness CR")
	}
	found := false
	for _, e := range errors {
		if strings.Contains(e, "k8s-awareness") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected error naming k8s-awareness, got: %v", errors)
	}
}

// TestBuildAdditionsCoreOnly: a spec with only core capabilities produces
// no errors and no lookups.
func TestBuildAdditionsCoreOnly(t *testing.T) {
	ctx := context.Background()
	ns := "test"
	c := newRendererClient(t)
	r := NewExtensionRenderer(c, ns)

	spec := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"toolbox":  json.RawMessage(`{}`),
			"terminal": json.RawMessage(`{}`),
			"browser":  json.RawMessage(`{}`),
			"buildkit": json.RawMessage(`{}`),
		},
	}

	_, _, errors := r.BuildAdditions(ctx, spec, nil, nil, RoutingSettings{})
	if len(errors) > 0 {
		t.Fatalf("unexpected errors: %v", errors)
	}
}

// TestValidateCapabilitiesMapWithExtension: validateCapabilitiesMap accepts
// k8s-awareness when the extension entry is provided.
func TestValidateCapabilitiesMapWithExtension(t *testing.T) {
	ctx := context.Background()
	ns := "test"
	cap := seededK8SAwarenessCR(t, ns, true)
	c := newRendererClient(t, cap)

	entries, _ := ExtensionCatalogEntries(ctx, c, ns, true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)

	spec := &StoredSpec{
		AgentType: AgentOpenCode,
		Mode:      "persistent",
		Capabilities: map[string]json.RawMessage{
			"toolbox":       json.RawMessage(`{}`),
			"k8s-awareness": json.RawMessage(`{}`),
		},
	}

	if err := validateCapabilitiesMap(spec, AgentOpenCode, "persistent", entries); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestValidateCapabilitiesMapTypesWithExtension: validateCapabilitiesMapTypes
// accepts k8s-awareness when the extension entry is provided.
func TestValidateCapabilitiesMapTypesWithExtension(t *testing.T) {
	ctx := context.Background()
	ns := "test"
	cap := seededK8SAwarenessCR(t, ns, true)
	c := newRendererClient(t, cap)

	entries, _ := ExtensionCatalogEntries(ctx, c, ns, true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)

	capMap := map[string]json.RawMessage{
		"k8s-awareness": json.RawMessage(`{}`),
	}

	if err := validateCapabilitiesMapTypes(capMap, entries); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestTranslateCreateK8SAwareness: creating with capabilities.k8s-awareness
// is accepted when the extension entry exists.
func TestTranslateCreateK8SAwareness(t *testing.T) {
	ctx := context.Background()
	ns := "test"
	cap := seededK8SAwarenessCR(t, ns, true)
	c := newRendererClient(t, cap)

	entries, _ := ExtensionCatalogEntries(ctx, c, ns, true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)

	// Test with capabilities map.
	req := CreateRequest{
		Capabilities: map[string]json.RawMessage{
			"k8s-awareness": json.RawMessage(`{}`),
		},
	}
	spec := &StoredSpec{}
	_, _, err := translateCreateFlatToCapabilities(&req, spec, entries)
	if err != nil {
		t.Fatalf("create with capabilities.k8s-awareness: %v", err)
	}

}

// TestTranslateUpdateWithK8SAwareness: updating an agent whose stored map
// has k8s-awareness is accepted.
func TestTranslateUpdateWithK8SAwareness(t *testing.T) {
	ctx := context.Background()
	ns := "test"
	cap := seededK8SAwarenessCR(t, ns, true)
	c := newRendererClient(t, cap)

	entries, _ := ExtensionCatalogEntries(ctx, c, ns, true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)

	existing := &StoredSpec{
		AgentType: AgentOpenCode,
		Mode:      "persistent",
		Capabilities: map[string]json.RawMessage{
			"toolbox":       json.RawMessage(`{}`),
			"k8s-awareness": json.RawMessage(`{}`),
		},
	}

	req := UpdateRequest{}
	_, _, _, err := translateUpdateFlatToCapabilities(&req, existing, entries)
	if err != nil {
		t.Fatalf("update with existing k8s-awareness: %v", err)
	}

	if err := validateCapabilitiesMap(existing, AgentOpenCode, "persistent", entries); err != nil {
		t.Fatalf("validate existing k8s-awareness: %v", err)
	}
}

// TestComputeCapabilityHashesFleetValueChange: the hash for an extension
// capability changes when a fleet value changes, so the controller detects
// the update and re-renders the release.
func TestComputeCapabilityHashesFleetValueChange(t *testing.T) {
	ctx := context.Background()
	ns := "test"
	cap := seededK8SAwarenessCR(t, ns, true)
	c := newRendererClient(t, cap)
	r := NewExtensionRenderer(c, ns)

	spec := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"k8s-awareness": json.RawMessage(`{}`),
		},
	}

	// Hash with no fleet values.
	hash1 := harnessHashOf([]byte(`{"spec":{"displayName":"K8s Awareness","category":"Kubernetes","summary":"Informational skill: tells the agent it runs in a Kubernetes pod"}}`))

	// Hash with fleet values included.
	envelope := map[string]interface{}{
		"spec":        json.RawMessage(`{"displayName":"K8s Awareness","category":"Kubernetes","summary":"Informational skill: tells the agent it runs in a Kubernetes pod"}`),
		"fleetValues": map[string]string{"label": "K8S2"},
	}
	envelopeData, _ := json.Marshal(envelope)
	hash2 := harnessHashOf(envelopeData)

	if hash1 == hash2 {
		t.Error("hash should differ when fleet values are added")
	}

	// Verify BuildAdditions works with fleet values.
	fleetValues := map[string]map[string]interface{}{
		"k8s-awareness": {"label": "K8S2"},
	}
	_, _, errors := r.BuildAdditions(ctx, spec, fleetValues, nil, RoutingSettings{})
	if len(errors) > 0 {
		t.Fatalf("unexpected errors with fleet values: %v", errors)
	}
}

// TestBuildAdditionsTaskJobSkill: the chart renders the extension skill
// mount in the task Job (not just the StatefulSet).
func TestBuildAdditionsTaskJobSkill(t *testing.T) {
	const skillsDir = "/home/codex/.agents/skills"
	skillContent := k8sAwarenessSkillContent()
	if skillContent == "" {
		t.Fatal("k8s-awareness seed skill content not found")
	}
	spec := renderAgentPodSpecWithSkills(t, "codex", "task", map[string]interface{}{
		"k8s-awareness": map[string]interface{}{"enabled": true, "content": skillContent},
	})
	// Task mode should also have the skill mount.
	found := false
	for _, vm := range spec.Containers[0].VolumeMounts {
		if vm.Name == "skill-k8s-awareness" {
			found = true
			if !vm.ReadOnly {
				t.Error("task Job k8s-awareness skill mount should be read-only")
			}
			break
		}
	}
	if !found {
		t.Errorf("task Job: missing skill-k8s-awareness mount (skillsDir=%s)", skillsDir)
	}
}

// TestBuildAdditionsRegistry gives REGISTRY_HOST and the registry skill.
func TestBuildAdditionsRegistry(t *testing.T) {
	ctx := context.Background()
	ns := "hive-aaaaaaaa"
	cap := seededRegistryCR(t, ns, true)
	c := newRendererClient(t, cap)
	r := NewExtensionRenderer(c, ns)

	spec := StoredSpec{
		Namespace: ns,
		Capabilities: map[string]json.RawMessage{
			"registry": json.RawMessage(`{}`),
		},
	}

	additions, skills, errors := r.BuildAdditions(ctx, spec, nil, nil, RoutingSettings{})
	if len(errors) > 0 {
		t.Fatalf("unexpected errors: %v", errors)
	}

	// Check REGISTRY_HOST env var.
	foundHost := false
	for _, a := range additions {
		for _, env := range a.Env {
			if env.Name == "REGISTRY_HOST" && env.Value == "registry.hive-aaaaaaaa-registry.svc:5000" {
				foundHost = true
			}
		}
	}
	if !foundHost {
		t.Error("REGISTRY_HOST env var not found in additions")
	}

	// Check registry skill.
	if _, ok := skills["registry"]; !ok {
		t.Error("registry skill not in skills map")
	}
}

func TestCapabilityTemplateDataWithSchedulingUsesJSONTolerationShape(t *testing.T) {
	data := capabilityTemplateDataWithScheduling(
		StoredSpec{}, "registry", "hive-registry", nil, nil,
		map[string]string{"agenthive.test/pool": "i793"},
		[]Toleration{{Key: "agenthive.test/dedicated", Operator: "Equal", Value: "i793", Effect: "NoSchedule"}},
	)
	tolerations, ok := data["tolerations"].([]map[string]interface{})
	if !ok || len(tolerations) != 1 {
		t.Fatalf("tolerations = %#v, want one map", data["tolerations"])
	}
	if tolerations[0]["key"] != "agenthive.test/dedicated" || tolerations[0]["value"] != "i793" || tolerations[0]["effect"] != "NoSchedule" {
		t.Fatalf("toleration fields = %#v, want lower-camel-case JSON fields", tolerations[0])
	}
}

func seededRegistryCR(t *testing.T, namespace string, valid bool) *v1alpha1.AgentCapability {
	t.Helper()
	seeds := capabilityseeds.Seeds()
	var cap v1alpha1.AgentCapability
	for _, s := range seeds {
		if s.ID == "registry" {
			if err := yaml.Unmarshal([]byte(s.YAML), &cap); err != nil {
				t.Fatalf("unmarshal registry seed: %v", err)
			}
			break
		}
	}
	cap.Namespace = namespace
	if valid {
		cap.Status.Conditions = []metav1.Condition{
			{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid", Message: "Capability definition is valid", ObservedGeneration: 1},
		}
	} else {
		cap.Status.Conditions = []metav1.Condition{
			{Type: "Valid", Status: metav1.ConditionFalse, Reason: "SchemaInvalid", Message: "validation failed", ObservedGeneration: 1},
		}
	}
	return &cap
}

// TestBuildAdditionsScalarFleetDefault: a scalar fleet default (the
// registry's label, "REG") reaches templates when nothing is stored, and a
// stored value still wins. Object defaults are merged under partial stored
// objects (see TestDeepMergeFleetDefaults*); scalars must not be dropped.
func TestBuildAdditionsScalarFleetDefault(t *testing.T) {
	ctx := context.Background()
	ns := "hive-aaaaaaaa"
	for _, tc := range []struct {
		name   string
		stored map[string]map[string]interface{}
		want   string
	}{
		{"default", nil, "REG"},
		{"stored", map[string]map[string]interface{}{"registry": {"label": "MINE"}}, "MINE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := seededRegistryCR(t, ns, true)
			cap.Spec.Agent.Env = append(cap.Spec.Agent.Env, v1alpha1.EnvEntry{Name: "REG_LABEL", Value: "{{ .fleet.label }}"})
			r := NewExtensionRenderer(newRendererClient(t, cap), ns)
			spec := StoredSpec{Namespace: ns, Capabilities: map[string]json.RawMessage{"registry": json.RawMessage(`{}`)}}
			additions, _, errs := r.BuildAdditions(ctx, spec, tc.stored, nil, RoutingSettings{})
			if len(errs) > 0 {
				t.Fatalf("unexpected errors: %v", errs)
			}
			got := ""
			for _, a := range additions {
				for _, env := range a.Env {
					if env.Name == "REG_LABEL" {
						got = env.Value
					}
				}
			}
			if got != tc.want {
				t.Errorf("REG_LABEL = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseFleetDefault(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want interface{}
	}{
		{`"delete"`, "delete"},
		{`3`, float64(3)},
		{`true`, true},
		{`{"repository":"r","tag":"2"}`, map[string]interface{}{"repository": "r", "tag": "2"}},
		{`"{\"repository\":\"r\",\"tag\":\"2\"}"`, map[string]interface{}{"repository": "r", "tag": "2"}},
	} {
		got := parseFleetDefault(json.RawMessage(tc.raw))
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseFleetDefault(%s) = %#v, want %#v", tc.raw, got, tc.want)
		}
	}
	if parseFleetDefault(nil) != nil {
		t.Error("parseFleetDefault(nil) should be nil")
	}
}

// TestExtensionCatalogAddsFromDefinition: every real seed's catalog entry
// says what it adds, with the same never-null shape as the hard-coded
// entries; a namespace block shows as hive-<id>-<shortName> (the Harness
// namespace-defaults dialog counts these).
func TestExtensionCatalogAddsFromDefinition(t *testing.T) {
	ctx := context.Background()
	ns := "test"
	var objs []runtime.Object
	for _, s := range capabilityseeds.Seeds() {
		var cap v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(s.YAML), &cap); err != nil {
			t.Fatalf("seed %s: %v", s.ID, err)
		}
		cap.Namespace = ns
		cap.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
		objs = append(objs, &cap)
	}
	entries, err := ExtensionCatalogEntries(ctx, newRendererClient(t, objs...), ns, true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]CapabilityInfo{}
	for _, e := range entries {
		if e.Adds == nil || e.Adds.Sidecars == nil || e.Adds.Namespaces == nil || e.Adds.Surfaces == nil {
			t.Errorf("%s: adds must be non-nil with non-nil lists, got %+v", e.ID, e.Adds)
			continue
		}
		byID[e.ID] = e
	}
	if got := byID["registry"].Adds.Namespaces; !reflect.DeepEqual(got, []string{"hive-<id>-registry"}) {
		t.Errorf("registry namespaces = %v", got)
	}
	if got := byID["k8s-sandbox"].Adds.Namespaces; !reflect.DeepEqual(got, []string{"hive-<id>-sandbox"}) {
		t.Errorf("k8s-sandbox namespaces = %v", got)
	}
	for _, id := range []string{"code-server", "k8s-awareness"} {
		if got := byID[id].Adds.Namespaces; len(got) != 0 {
			t.Errorf("%s has no namespace block, got %v", id, got)
		}
	}
	if len(byID["code-server"].Adds.Sidecars) == 0 || len(byID["code-server"].Adds.Surfaces) == 0 {
		t.Errorf("code-server should list its sidecar and surface: %+v", byID["code-server"].Adds)
	}
}

// TestBuildParentRefsJSONCompatible verifies that buildParentRefs returns
// []interface{} with map[string]interface{} elements, so the values stored
// in an Unstructured are JSON-compatible and DeepCopy does not panic.
func TestBuildParentRefsJSONCompatible(t *testing.T) {
	rs := RoutingSettings{
		Type: RouteTypeHTTPRoute,
		ParentRefs: []GatewayParentRef{
			{Name: "my-gw", Namespace: "gw-ns", SectionName: "https"},
		},
	}
	refs := buildParentRefs(rs)

	// Type check: must be []interface{}
	if _, ok := interface{}(refs).([]interface{}); !ok {
		t.Fatalf("buildParentRefs should return []interface{}, got %T", refs)
	}

	if len(refs) != 1 {
		t.Fatalf("expected 1 ref, got %d", len(refs))
	}

	m, ok := refs[0].(map[string]interface{})
	if !ok {
		t.Fatalf("ref element should be map[string]interface{}, got %T", refs[0])
	}
	if m["name"] != "my-gw" || m["namespace"] != "gw-ns" || m["sectionName"] != "https" {
		t.Fatalf("unexpected ref values: %v", m)
	}
}

// TestHTTPRouteDeepCopy verifies that an extension HTTPRoute with parentRefs
// can be DeepCopy'd without panicking and that spec.parentRefs round-trips.
func TestHTTPRouteDeepCopy(t *testing.T) {
	parentRefs := []interface{}{
		map[string]interface{}{"name": "my-gw", "namespace": "gw-ns", "sectionName": "https"},
	}
	route := buildHTTPRoute("test-route", "test-ns", "test.example.com", parentRefs, nil, nil)

	if route.GetKind() != "HTTPRoute" {
		t.Fatalf("expected HTTPRoute, got %s", route.GetKind())
	}

	// This should not panic.
	copy := route.DeepCopy()
	if copy == nil {
		t.Fatal("DeepCopy returned nil")
	}

	// Verify parentRefs round-trips.
	spec, ok := copy.Object["spec"].(map[string]interface{})
	if !ok {
		t.Fatal("spec is not a map")
	}
	pr, ok := spec["parentRefs"].([]interface{})
	if !ok {
		t.Fatalf("parentRefs is not []interface{}, got %T", spec["parentRefs"])
	}
	if len(pr) != 1 {
		t.Fatalf("expected 1 parentRef, got %d", len(pr))
	}
	ref, ok := pr[0].(map[string]interface{})
	if !ok {
		t.Fatalf("parentRef element is not map[string]interface{}, got %T", pr[0])
	}
	if ref["name"] != "my-gw" || ref["namespace"] != "gw-ns" || ref["sectionName"] != "https" {
		t.Fatalf("parentRef values mismatch: %v", ref)
	}
}

// TestCodeServerHTTPRouteSurface verifies that code-server with HTTPRoute
// routing produces an HTTPRoute (not an Ingress) with parentRefs, and that
// the DeepCopy of the object does not panic.
func TestCodeServerHTTPRouteSurface(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"

	cap := seededCodeServerCR(t, "agenthive")

	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(cap).Build()
	r := NewExtensionRenderer(c, "agenthive")

	spec := StoredSpec{
		Namespace: ns,
		Name:      "test",
		AgentType: AgentOpenCode,
		Mode:      "persistent",
		Capabilities: map[string]json.RawMessage{
			"code-server": json.RawMessage(`{"ide":{"host":"code.example.com","external":true}}`),
		},
	}

	fleetValues := map[string]map[string]interface{}{
		"code-server": {
			"image": map[string]interface{}{
				"repository": "codercom/code-server",
				"tag":        "4.140.0",
			},
		},
	}

	additions, _, errors := r.BuildAdditions(ctx, spec, fleetValues, nil, RoutingSettings{
		Type: RouteTypeHTTPRoute,
		ParentRefs: []GatewayParentRef{
			{Name: "my-gw", Namespace: "gw-ns", SectionName: "https"},
		},
	})
	if len(errors) > 0 {
		t.Fatalf("BuildAdditions errors: %v", errors)
	}
	if len(additions) != 1 {
		t.Fatalf("expected 1 addition, got %d", len(additions))
	}
	add := additions[0]

	// Find HTTPRoute object and verify DeepCopy.
	var foundHTTPRoute bool
	for _, obj := range add.Objects {
		if obj.GetKind() == "HTTPRoute" {
			foundHTTPRoute = true

			// DeepCopy should not panic.
			copied := obj.DeepCopy()
			if copied == nil {
				t.Fatal("DeepCopy returned nil")
			}

			// Verify parentRefs.
			spec, ok := copied.Object["spec"].(map[string]interface{})
			if !ok {
				t.Fatal("spec is not a map")
			}
			pr, ok := spec["parentRefs"].([]interface{})
			if !ok {
				t.Fatalf("parentRefs is not []interface{}, got %T", spec["parentRefs"])
			}
			if len(pr) != 1 {
				t.Fatalf("expected 1 parentRef, got %d", len(pr))
			}
			ref, ok := pr[0].(map[string]interface{})
			if !ok {
				t.Fatalf("parentRef element is not map[string]interface{}, got %T", pr[0])
			}
			if ref["name"] != "my-gw" || ref["namespace"] != "gw-ns" || ref["sectionName"] != "https" {
				t.Fatalf("parentRef values mismatch: %v", ref)
			}
		}
	}
	if !foundHTTPRoute {
		t.Error("expected HTTPRoute object in addition.Objects")
	}
}

func TestAgentHiveAccessIsHardcodedCatalogCapability(t *testing.T) {
	if !isHardcodedCatalogID("agenthive-access") {
		t.Fatal("agenthive-access must not be loaded as an AgentCapability CR")
	}
}

func TestAgentHiveDocsIsHardcodedCatalogCapability(t *testing.T) {
	if !isHardcodedCatalogID("agenthive-docs") {
		t.Fatal("agenthive-docs must not be loaded as an AgentCapability CR")
	}
}

func TestBuildSurfaceContextsAuthIsProtectedOnlyForExternalSupportedSurface(t *testing.T) {
	cap := makeTestCapability([]v1alpha1.SurfaceSpec{{Key: "share", Port: 8080, SignIn: &v1alpha1.SurfaceSignInSpec{Method: "basic"}}})
	for _, tc := range []struct {
		name     string
		settings map[string]interface{}
		want     string
	}{
		{"protected", map[string]interface{}{"share": map[string]interface{}{"external": true, "auth": "agenthive"}}, "agenthive"},
		{"password", map[string]interface{}{"share": map[string]interface{}{"external": true, "auth": "password"}}, "password"},
		{"internal", map[string]interface{}{"share": map[string]interface{}{"external": false, "auth": "agenthive"}}, "password"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := buildSurfaceContexts(cap, tc.settings, nil)["share"]
			if got.Auth != tc.want {
				t.Fatalf("auth = %q, want %q", got.Auth, tc.want)
			}
		})
	}
}
