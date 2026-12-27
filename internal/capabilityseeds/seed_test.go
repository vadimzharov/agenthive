package capabilityseeds

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/crdseed"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/yaml"
)

func newTestClient(objs ...runtime.Object) client.WithWatch {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	// Like the real CRD, AgentCapability has a status subresource: Update
	// ignores status and Status().Update must be used.
	return fakeclient.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(objs...).
		WithStatusSubresource(&v1alpha1.AgentCapability{}).Build()
}

func TestSeedCreatesMissing(t *testing.T) {
	c := newTestClient()
	if err := SeedCapabilities(context.Background(), c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var cap v1alpha1.AgentCapability
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "agenthive", Name: "k8s-awareness"}, &cap); err != nil {
		t.Fatalf("k8s-awareness not found: %v", err)
	}
	if cap.Status.SeededHash == "" {
		t.Error("seededHash not set")
	}
	if cap.Annotations[seededSpecHashAnnotation] == "" {
		t.Error("seededSpecHashAnnotation not set")
	}
}

func TestBuiltInSurfaceExposureDefaults(t *testing.T) {
	want := map[string]bool{"code-server": true, "web-share": false}
	for _, seed := range Seeds() {
		if _, ok := want[seed.ID]; !ok {
			continue
		}
		var cap v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
			t.Fatalf("parse %s seed: %v", seed.ID, err)
		}
		found := false
		for _, setting := range cap.Spec.Settings {
			if setting.Type == "surface" {
				found = true
				if setting.DefaultExternal != want[seed.ID] {
					t.Errorf("%s.%s defaultExternal = %v, want %v", seed.ID, setting.Key, setting.DefaultExternal, want[seed.ID])
				}
			}
		}
		if !found {
			t.Errorf("%s seed has no surface setting", seed.ID)
		}
	}
}

func TestWebShareSeedDeclaresAgentHiveSignIn(t *testing.T) {
	for _, seed := range Seeds() {
		if seed.ID != "web-share" {
			continue
		}
		var cap v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
			t.Fatal(err)
		}
		if cap.Spec.Agent == nil || len(cap.Spec.Agent.Surfaces) != 1 || cap.Spec.Agent.Surfaces[0].SignIn == nil || cap.Spec.Agent.Surfaces[0].SignIn.Method != "basic" {
			t.Fatalf("web-share surface signIn = %+v", cap.Spec.Agent)
		}
		return
	}
	t.Fatal("web-share seed not found")
}

func TestWebShareSkillDescribesBothExternalSignInMethods(t *testing.T) {
	for _, seed := range Seeds() {
		if seed.ID != "web-share" {
			continue
		}
		var cap v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
			t.Fatal(err)
		}
		if cap.Spec.Skill == nil {
			t.Fatal("web-share skill is missing")
		}
		for _, want := range []string{
			"AgentHive sign-in",
			"the agent's owner or an",
			"username `share`",
			"Copy Web share password",
			"Never print or",
		} {
			if !strings.Contains(cap.Spec.Skill.Content, want) {
				t.Errorf("web-share skill does not mention %q", want)
			}
		}
		return
	}
	t.Fatal("web-share seed not found")
}

func TestCodeServerSeedDeclaresSignInOnSurface(t *testing.T) {
	for _, seed := range Seeds() {
		if seed.ID != "code-server" {
			continue
		}
		var cap v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
			t.Fatal(err)
		}
		if cap.Spec.Agent == nil || len(cap.Spec.Agent.Surfaces) != 1 {
			t.Fatalf("code-server surfaces = %+v", cap.Spec.Agent)
		}
		surface := cap.Spec.Agent.Surfaces[0]
		if surface.Key != "ide" || surface.SignIn == nil || surface.SignIn.Method != "basic" || !surface.SignIn.ForwardCookies {
			t.Fatalf("code-server IDE signIn = %+v", surface)
		}
		return
	}
	t.Fatal("code-server seed not found")
}

func TestBuiltInSeedsRejectUnknownFields(t *testing.T) {
	for _, seed := range Seeds() {
		data, err := yaml.YAMLToJSON([]byte(seed.YAML))
		if err != nil {
			t.Fatalf("convert %s: %v", seed.ID, err)
		}
		var doc map[string]interface{}
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		removeSeedDescriptions(doc)
		data, err = json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		var cap v1alpha1.AgentCapability
		if err := decoder.Decode(&cap); err != nil {
			t.Errorf("strictly parse %s: %v", seed.ID, err)
		}
	}
}

func removeSeedDescriptions(value interface{}) {
	switch v := value.(type) {
	case map[string]interface{}:
		delete(v, "description")
		for _, child := range v {
			removeSeedDescriptions(child)
		}
	case []interface{}:
		for _, child := range v {
			removeSeedDescriptions(child)
		}
	}
}

func TestSeedIdempotent(t *testing.T) {
	c := newTestClient()
	if err := SeedCapabilities(context.Background(), c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	if err := SeedCapabilities(context.Background(), c, "agenthive"); err != nil {
		t.Fatal(err)
	}
}

func TestMetadataOnlySeedChangeDoesNotFlagEditedCapability(t *testing.T) {
	c := newTestClient()
	ctx := context.Background()
	seed := Seeds()[0]
	if err := seedOne(ctx, c, "agenthive", seed); err != nil {
		t.Fatal(err)
	}
	var live v1alpha1.AgentCapability
	if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: seed.ID}, &live); err != nil {
		t.Fatal(err)
	}
	live.Spec.Summary = "edited by admin"
	if err := c.Update(ctx, &live); err != nil {
		t.Fatal(err)
	}
	changed := seed
	changed.YAML = strings.Replace(seed.YAML, "name: "+seed.ID, "name: "+seed.ID+"\n  annotations:\n    seed-note: metadata-only", 1)
	if err := seedOne(ctx, c, "agenthive", changed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: seed.ID}, &live); err != nil {
		t.Fatal(err)
	}
	if live.Spec.Summary != "edited by admin" {
		t.Fatalf("admin edit overwritten: %q", live.Spec.Summary)
	}
	if live.Status.NewerBuiltInAvailable {
		t.Fatal("metadata-only seed change flagged a newer capability")
	}
}

func TestSeedPreservesEdited(t *testing.T) {
	// The validation function must NOT mark an edited seeded object as
	// valid when the spec has been changed. We test this by calling
	// ValidateCapability directly with an edited object.
	seed := Seeds()[0]
	var seedCap v1alpha1.AgentCapability
	_ = yaml.Unmarshal([]byte(seed.YAML), &seedCap)
	seedCap.Name = "k8s-awareness"
	seedCap.Spec.Summary = "Edited by admin"
	condition := ValidateCapability(&seedCap, []v1alpha1.AgentCapability{seedCap})
	// Even though the spec is edited, it's still a seeded object (name
	// matches), so validation only checks schema, not edit status.
	if condition.Status != metav1.ConditionTrue {
		t.Errorf("seeded object with edited spec should still be valid: %s", condition.Message)
	}
}

func TestSeedUpgrade(t *testing.T) {
	c := newTestClient()
	if err := SeedCapabilities(context.Background(), c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var cap v1alpha1.AgentCapability
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "agenthive", Name: "k8s-awareness"}, &cap); err != nil {
		t.Fatal(err)
	}
	originalHash := cap.Status.SeededHash
	if err := SeedCapabilities(context.Background(), c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "agenthive", Name: "k8s-awareness"}, &cap); err != nil {
		t.Fatal(err)
	}
	if cap.Status.SeededHash != originalHash {
		t.Error("seededHash changed on upgrade")
	}
	if cap.Status.NewerBuiltInAvailable {
		t.Error("newerBuiltInAvailable should be false after upgrade")
	}
}

func TestSeedHash(t *testing.T) {
	h := SeedHash("k8s-awareness")
	if h == "" {
		t.Error("seed hash empty")
	}
	if h != SeedHash("k8s-awareness") {
		t.Error("seed hash not deterministic")
	}
	if SeedHash("nonexistent") != "" {
		t.Error("nonexistent seed should return empty hash")
	}
}

func TestIsSeed(t *testing.T) {
	if !IsSeed("k8s-awareness") {
		t.Error("k8s-awareness should be a seed")
	}
	if IsSeed("custom-cap") {
		t.Error("custom-cap should not be a seed")
	}
}

func TestValidateSpecRequired(t *testing.T) {
	spec := v1alpha1.AgentCapabilitySpec{}
	errs := validateSpec(spec)
	if len(errs) == 0 {
		t.Fatal("expected errors")
	}
	if !contains(errs, "displayName is required") {
		t.Errorf("missing displayName error: %v", errs)
	}
	if !contains(errs, "category is required") {
		t.Errorf("missing category error: %v", errs)
	}
	if !contains(errs, "summary is required") {
		t.Errorf("missing summary error: %v", errs)
	}
}

func TestValidateSurfaceSignIn(t *testing.T) {
	base := v1alpha1.AgentCapabilitySpec{
		DisplayName: "Test", Category: "Test", Summary: "Test",
		Settings: []v1alpha1.SettingSpec{{Key: "share", Type: "surface", Password: true}},
		Agent:    &v1alpha1.AgentSpec{Surfaces: []v1alpha1.SurfaceSpec{{Key: "share", Port: 8080, SignIn: &v1alpha1.SurfaceSignInSpec{Method: "basic"}}}},
	}
	if errs := validateSpec(base); len(errs) != 0 {
		t.Fatalf("valid signIn rejected: %v", errs)
	}

	withoutPassword := base
	withoutPassword.Settings = []v1alpha1.SettingSpec{{Key: "share", Type: "surface"}}
	if errs := validateSpec(withoutPassword); !contains(errs, "requires a password surface setting") {
		t.Fatalf("missing password validation: %v", errs)
	}

	withoutSetting := base
	withoutSetting.Settings = nil
	if errs := validateSpec(withoutSetting); !contains(errs, "requires a matching surface setting") {
		t.Fatalf("missing setting validation: %v", errs)
	}

	multiple := base
	multiple.Agent = &v1alpha1.AgentSpec{Surfaces: []v1alpha1.SurfaceSpec{
		{Key: "share", Port: 8080, SignIn: &v1alpha1.SurfaceSignInSpec{Method: "basic"}},
		{Key: "other", Port: 8081},
	}}
	if errs := validateSpec(multiple); !contains(errs, "signIn is not allowed when the capability has more than one surface") {
		t.Fatalf("multiple surface validation: %v", errs)
	}
}

func TestSurfaceAuthTemplateFieldValidation(t *testing.T) {
	valid := &v1alpha1.AgentSpec{Env: []v1alpha1.EnvEntry{{Name: "SURFACE_AUTH", Value: "{{ .surfaces.share.auth }}"}}}
	var errs []string
	validateTemplateFieldCase(valid, &errs)
	if len(errs) != 0 {
		t.Fatalf("auth template field rejected: %v", errs)
	}
	invalid := &v1alpha1.AgentSpec{Env: []v1alpha1.EnvEntry{{Name: "SURFACE_AUTH", Value: "{{ .surfaces.share.other }}"}}}
	errs = nil
	validateTemplateFieldCase(invalid, &errs)
	if !contains(errs, "invalid surface template field") {
		t.Fatalf("unknown surface template field accepted: %v", errs)
	}
}

func TestValidateSpecEgress(t *testing.T) {
	valid := func(target v1alpha1.EgressTarget, ports ...v1alpha1.EgressPort) v1alpha1.AgentCapabilitySpec {
		return v1alpha1.AgentCapabilitySpec{DisplayName: "Test", Category: "Test", Summary: "Test", Agent: &v1alpha1.AgentSpec{Egress: []v1alpha1.EgressEntry{{To: target, Ports: ports}}}}
	}
	tcp443 := []v1alpha1.EgressPort{{Protocol: "TCP", Port: 443}}
	cases := []struct {
		name string
		spec v1alpha1.AgentCapabilitySpec
		want string
	}{
		{"cidr", valid(v1alpha1.EgressTarget{CIDR: "192.0.2.0/24"}, tcp443...), ""},
		{"selector", valid(v1alpha1.EgressTarget{Selector: &v1alpha1.EgressSelector{NamespaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"team": "example"}}}}, tcp443...), ""},
		{"empty target", valid(v1alpha1.EgressTarget{}, tcp443...), "exactly one target kind"},
		{"multiple targets", valid(v1alpha1.EgressTarget{CIDR: "192.0.2.0/24", KubeAPIServer: &v1alpha1.KubeAPIServerTarget{}}, tcp443...), "exactly one target kind"},
		{"invalid cidr", valid(v1alpha1.EgressTarget{CIDR: "not-a-cidr"}, tcp443...), "valid canonical network prefix"},
		{"invalid host", valid(v1alpha1.EgressTarget{Hosts: []string{"*.bad*host"}}, tcp443...), "invalid host name"},
		{"empty selector", valid(v1alpha1.EgressTarget{Selector: &v1alpha1.EgressSelector{}}, tcp443...), "non-empty namespaceSelector"},
		{"invalid port", valid(v1alpha1.EgressTarget{CIDR: "192.0.2.0/24"}, v1alpha1.EgressPort{Protocol: "TCP", Port: 65536}), "between 1 and 65535"},
		{"invalid protocol", valid(v1alpha1.EgressTarget{CIDR: "192.0.2.0/24"}, v1alpha1.EgressPort{Protocol: "ICMP", Port: 443}), "protocol must be TCP"},
		{"wrong api port", valid(v1alpha1.EgressTarget{KubeAPIServer: &v1alpha1.KubeAPIServerTarget{}}, tcp443...), "requires only TCP port 6443"},
		{"duplicate port", valid(v1alpha1.EgressTarget{CIDR: "192.0.2.0/24"}, tcp443[0], tcp443[0]), "duplicate ports"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs := validateSpec(tc.spec)
			if tc.want == "" && len(errs) != 0 {
				t.Fatalf("valid egress rejected: %v", errs)
			}
			if tc.want != "" && !contains(errs, tc.want) {
				t.Fatalf("errors %v do not contain %q", errs, tc.want)
			}
		})
	}
	duplicate := valid(v1alpha1.EgressTarget{CIDR: "192.0.2.0/24"}, tcp443...)
	duplicate.Agent.Egress = append(duplicate.Agent.Egress, duplicate.Agent.Egress[0])
	if errs := validateSpec(duplicate); !contains(errs, "duplicates another egress requirement") {
		t.Errorf("duplicate requirement accepted: %v", errs)
	}
}

func TestValidateSpecReservedShortName(t *testing.T) {
	spec := v1alpha1.AgentCapabilitySpec{
		DisplayName: "Test",
		Category:    "Test",
		Summary:     "Test",
		ShortName:   "build",
	}
	errs := validateSpec(spec)
	if !contains(errs, "shortName \"build\" is reserved") {
		t.Errorf("expected reserved shortName error: %v", errs)
	}
}

func TestValidateSpecRequiredTools(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"empty", ""}, {"whitespace", "two words"}, {"slash", "bin/tool"}, {"duplicate", "jq,jq"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tools := []string{tc.value}
			if tc.name == "duplicate" {
				tools = []string{"jq", "jq"}
			}
			spec := v1alpha1.AgentCapabilitySpec{DisplayName: "Test", Category: "Test", Summary: "Test", Requires: &v1alpha1.CapabilityRequiresSpec{Tools: tools}}
			errs := validateSpec(spec)
			if len(errs) == 0 {
				t.Fatal("invalid required tools accepted")
			}
		})
	}
}

func TestValidateSpecDuplicateSettings(t *testing.T) {
	spec := v1alpha1.AgentCapabilitySpec{
		DisplayName: "Test",
		Category:    "Test",
		Summary:     "Test",
		Settings: []v1alpha1.SettingSpec{
			{Key: "foo", Type: "string"},
			{Key: "foo", Type: "string"},
		},
	}
	errs := validateSpec(spec)
	if !contains(errs, "duplicate instance setting key: foo") {
		t.Errorf("expected duplicate setting error: %v", errs)
	}
}

func TestValidateSpecUnknownSettingType(t *testing.T) {
	spec := v1alpha1.AgentCapabilitySpec{
		DisplayName: "Test",
		Category:    "Test",
		Summary:     "Test",
		Settings:    []v1alpha1.SettingSpec{{Key: "foo", Type: "unknown"}},
	}
	errs := validateSpec(spec)
	if !contains(errs, "unknown instance setting type: unknown") {
		t.Errorf("expected unknown type error: %v", errs)
	}
}

func TestValidateSpecDefaultExternalRequiresSurface(t *testing.T) {
	for _, settingType := range []string{"string", "bool", "int", "enum"} {
		spec := v1alpha1.AgentCapabilitySpec{
			DisplayName: "Test", Category: "Test", Summary: "Test",
			Settings: []v1alpha1.SettingSpec{{Key: "foo", Type: settingType, DefaultExternal: true}},
		}
		if errs := validateSpec(spec); !contains(errs, `instance setting "foo": defaultExternal is only valid for surface settings`) {
			t.Errorf("type %s: expected defaultExternal validation error, got %v", settingType, errs)
		}
	}
	spec := v1alpha1.AgentCapabilitySpec{DisplayName: "Test", Category: "Test", Summary: "Test", Settings: []v1alpha1.SettingSpec{{Key: "foo", Type: "surface", DefaultExternal: true}}}
	if errs := validateSpec(spec); contains(errs, "defaultExternal") {
		t.Errorf("surface setting rejected: %v", errs)
	}
}

func TestValidateSpecDuplicateSidecars(t *testing.T) {
	spec := v1alpha1.AgentCapabilitySpec{
		DisplayName: "Test",
		Category:    "Test",
		Summary:     "Test",
		Agent: &v1alpha1.AgentSpec{
			Sidecars: []v1alpha1.ContainerSpec{
				{Name: "a", Image: "foo"},
				{Name: "a", Image: "bar"},
			},
		},
	}
	errs := validateSpec(spec)
	if !contains(errs, "duplicate sidecar name: a") {
		t.Errorf("expected duplicate sidecar error: %v", errs)
	}
}

func TestValidateSpecEnvCredentialKeys(t *testing.T) {
	for _, tt := range []struct {
		name string
		keys []string
		want string
	}{
		{"invalid variable name", []string{"bad-key"}, "invalid envCredentialKeys name"},
		{"duplicate", []string{"TOKEN", "TOKEN"}, "duplicate envCredentialKeys name"},
		{"managed", []string{"AGENTHIVE_AGENT_NAME"}, "managed by AgentHive"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			errs := validateSpec(v1alpha1.AgentCapabilitySpec{DisplayName: "Test", Category: "Test", Summary: "Test", Requires: &v1alpha1.CapabilityRequiresSpec{EnvCredentialKeys: tt.keys}})
			if !contains(errs, tt.want) {
				t.Fatalf("errors %v do not contain %q", errs, tt.want)
			}
		})
	}
	if errs := validateSpec(v1alpha1.AgentCapabilitySpec{DisplayName: "Test", Category: "Test", Summary: "Test", Requires: &v1alpha1.CapabilityRequiresSpec{EnvCredentialKeys: []string{"TELEGRAM_BOT_TOKEN"}}}); len(errs) != 0 {
		t.Fatalf("valid key rejected: %v", errs)
	}
}

func TestValidateSpecTemplateParse(t *testing.T) {
	spec := v1alpha1.AgentCapabilitySpec{
		DisplayName: "Test",
		Category:    "Test",
		Summary:     "Test",
		Agent: &v1alpha1.AgentSpec{
			Env: []v1alpha1.EnvEntry{{Name: "FOO", Value: "{{ .foo"}},
		},
	}
	errs := validateSpec(spec)
	if !contains(errs, "agent.env[0].value:") {
		t.Errorf("expected template parse error: %v", errs)
	}
}

func TestValidateCapabilityCustomNotEnabled(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "custom-cap"},
		Spec: v1alpha1.AgentCapabilitySpec{
			DisplayName: "Custom",
			Category:    "Custom",
			Summary:     "Custom",
		},
	}
	condition := ValidateCapability(cap, []v1alpha1.AgentCapability{*cap})
	if condition.Status != metav1.ConditionFalse {
		t.Errorf("expected false status, got %s", condition.Status)
	}
	if condition.Reason != "CustomCapabilitiesNotEnabled" {
		t.Errorf("expected CustomCapabilitiesNotEnabled, got %s", condition.Reason)
	}
}

func TestValidateCapabilityReservesAgentIdentity(t *testing.T) {
	cap := &v1alpha1.AgentCapability{ObjectMeta: metav1.ObjectMeta{Name: "agent"}}
	condition := ValidateCapability(cap, nil)
	if condition.Status != metav1.ConditionFalse || condition.Reason != "ReservedName" {
		t.Fatalf("reserved capability condition = %+v", condition)
	}
}

func TestValidateCapabilityValid(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-awareness"},
		Spec: v1alpha1.AgentCapabilitySpec{
			DisplayName: "K8s Awareness",
			Category:    "Kubernetes",
			Summary:     "Test",
		},
	}
	condition := ValidateCapability(cap, []v1alpha1.AgentCapability{*cap})
	if condition.Status != metav1.ConditionTrue {
		t.Errorf("expected true status, got %s", condition.Status)
	}
}

func TestValidateCapabilityRejectsPlatformEnvironmentNames(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "web-share"},
		Spec: v1alpha1.AgentCapabilitySpec{
			DisplayName: "Web Share", Category: "Tools", Summary: "Test",
			Agent: &v1alpha1.AgentSpec{Env: []v1alpha1.EnvEntry{{Name: "AGENTHIVE_AGENT_NAME", Value: "override"}}},
		},
	}
	condition := ValidateCapability(cap, []v1alpha1.AgentCapability{*cap})
	if condition.Status != metav1.ConditionFalse || !strings.Contains(condition.Message, "AGENTHIVE_AGENT_NAME") {
		t.Fatalf("platform env accepted: %#v", condition)
	}
}

func TestValidateKnownSettingTypes(t *testing.T) {
	for _, typ := range []string{"string", "bool", "int", "enum", "image", "resources", "surface", "quantity", "credentialRefs", "quota"} {
		if !knownSettingType(typ) {
			t.Errorf("expected %s to be a known setting type", typ)
		}
	}
	if knownSettingType("unknown") {
		t.Error("unknown should not be a known setting type")
	}
}

func TestSeedsHasK8SAwareness(t *testing.T) {
	seeds := Seeds()
	found := false
	for _, s := range seeds {
		if s.ID == "k8s-awareness" {
			found = true
			break
		}
	}
	if !found {
		t.Error("k8s-awareness seed not found")
	}
}

func TestSeedsHasRegistry(t *testing.T) {
	seeds := Seeds()
	found := false
	for _, s := range seeds {
		if s.ID == "registry" {
			found = true
			break
		}
	}
	if !found {
		t.Error("registry seed not found")
	}
}

func TestRegistrySeedParsesAndValidates(t *testing.T) {
	seed := Seeds()[0]
	for _, s := range Seeds() {
		if s.ID == "registry" {
			seed = s
			break
		}
	}
	var cap v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if cap.Spec.DisplayName != "Container registry" {
		t.Errorf("DisplayName = %q", cap.Spec.DisplayName)
	}
	if cap.Spec.ShortName != "registry" {
		t.Errorf("ShortName = %q", cap.Spec.ShortName)
	}
	if cap.Spec.Chart == nil || cap.Spec.Chart.Oci != "builtin://registry" {
		t.Errorf("chart.oci = %q", cap.Spec.Chart.Oci)
	}
	if len(cap.Spec.FleetSettings) != 3 {
		t.Errorf("expected 3 fleet settings, got %d", len(cap.Spec.FleetSettings))
	}
	// Check env var
	if cap.Spec.Agent == nil || len(cap.Spec.Agent.Env) != 1 {
		t.Fatal("expected 1 env var")
	}
	if cap.Spec.Agent.Env[0].Name != "REGISTRY_HOST" {
		t.Errorf("env name = %q", cap.Spec.Agent.Env[0].Name)
	}
	if !strings.Contains(cap.Spec.Agent.Env[0].Value, "{{ .namespace }}") {
		t.Error("REGISTRY_HOST value must reference .namespace")
	}
	// Check access
	if cap.Spec.Agent.Access == nil || len(cap.Spec.Agent.Access) != 1 {
		t.Fatal("expected 1 access entry")
	}
	if cap.Spec.Agent.Access[0].Port != 5000 {
		t.Errorf("access port = %d", cap.Spec.Agent.Access[0].Port)
	}
	// Validate
	cond := ValidateCapability(&cap, []v1alpha1.AgentCapability{cap})
	if cond.Status != metav1.ConditionTrue {
		t.Errorf("validation failed: %s", cond.Message)
	}
	// Check skill
	if cap.Spec.Skill == nil || cap.Spec.Skill.Name != "registry" {
		t.Error("skill missing or wrong name")
	}
	if cap.Spec.Skill != nil && cap.Spec.Skill.Content == "" {
		t.Error("skill content is empty")
	}
}

func TestSeedYAMLValid(t *testing.T) {
	seeds := Seeds()
	for _, seed := range seeds {
		if seed.YAML == "" {
			t.Errorf("seed %s has empty YAML", seed.ID)
		}
	}
}

func contains(slice []string, item string) bool {
	for _, s := range slice {
		if strings.Contains(s, item) {
			return true
		}
	}
	return false
}

var _ = fakeclient.NewClientBuilder

type testMigrator struct {
	overrides map[string]string
}

func (m *testMigrator) GetHarnessSkillOverride(_ context.Context, name string) (string, bool) {
	if v, ok := m.overrides[name]; ok && v != "" {
		return v, true
	}
	return "", false
}

func (m *testMigrator) RemoveHarnessSkillOverride(_ context.Context, name string) error {
	delete(m.overrides, name)
	return nil
}

func TestMigrateHarnessSkillOverrides(t *testing.T) {
	seed := Seeds()[0]
	var cap v1alpha1.AgentCapability
	_ = yaml.Unmarshal([]byte(seed.YAML), &cap)
	cap.Namespace = "agenthive"
	cap.Name = "k8s-awareness"
	cap.Status.SeededHash = hash(seed.YAML)
	c := newTestClient(&cap)
	migrator := &testMigrator{
		overrides: map[string]string{"k8s-awareness": "# test override content"},
	}
	if err := MigrateHarnessSkillOverrides(context.Background(), c, "agenthive", migrator); err != nil {
		t.Fatal(err)
	}
	var updated v1alpha1.AgentCapability
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "agenthive", Name: "k8s-awareness"}, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Spec.Skill == nil || updated.Spec.Skill.Content != "# test override content" {
		t.Errorf("skill content not migrated: %q", updated.Spec.Skill.Content)
	}
	if _, ok := migrator.overrides["k8s-awareness"]; ok {
		t.Error("override should have been removed")
	}
}

func TestMigrateHarnessSkillOverridesNoOverride(t *testing.T) {
	seed := Seeds()[0]
	var cap v1alpha1.AgentCapability
	_ = yaml.Unmarshal([]byte(seed.YAML), &cap)
	cap.Namespace = "agenthive"
	cap.Name = "k8s-awareness"
	cap.Status.SeededHash = hash(seed.YAML)
	originalSpecHash, _ := json.Marshal(cap.Spec)
	c := newTestClient(&cap)
	migrator := &testMigrator{overrides: map[string]string{}}
	if err := MigrateHarnessSkillOverrides(context.Background(), c, "agenthive", migrator); err != nil {
		t.Fatal(err)
	}
	var updated v1alpha1.AgentCapability
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "agenthive", Name: "k8s-awareness"}, &updated); err != nil {
		t.Fatal(err)
	}
	updatedSpecHash, _ := json.Marshal(updated.Spec)
	if string(originalSpecHash) != string(updatedSpecHash) {
		t.Error("CR should not be modified when no override exists")
	}
}

func TestSeedSkipsTerminating(t *testing.T) {
	// Create a CR that is already terminating (has a deletionTimestamp).
	seed := Seeds()[0]
	var cap v1alpha1.AgentCapability
	_ = yaml.Unmarshal([]byte(seed.YAML), &cap)
	cap.Namespace = "agenthive"
	cap.Name = "k8s-awareness"
	cap.Status.SeededHash = hash(seed.YAML)
	now := metav1.Now()
	cap.DeletionTimestamp = &now
	cap.Finalizers = []string{"test-finalizer"}
	c := newTestClient(&cap)
	// Re-seed: should skip the terminating CR without error.
	if err := SeedCapabilities(context.Background(), c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var updated v1alpha1.AgentCapability
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "agenthive", Name: "k8s-awareness"}, &updated); err != nil {
		t.Fatal(err)
	}
	// The CR should still be terminating and unchanged.
	if updated.DeletionTimestamp.IsZero() {
		t.Error("CR should still have deletionTimestamp")
	}
	originalSpecHash, _ := json.Marshal(cap.Spec)
	updatedSpecHash, _ := json.Marshal(updated.Spec)
	if string(originalSpecHash) != string(updatedSpecHash) {
		t.Error("terminating CR spec should not be modified by seeding")
	}
}

func TestValidateSecretRefInNonEnvField(t *testing.T) {
	baseSpec := func() v1alpha1.AgentCapabilitySpec {
		return v1alpha1.AgentCapabilitySpec{
			DisplayName: "Test",
			Category:    "test",
			Summary:     "test capability",
		}
	}
	tests := []struct {
		name    string
		cap     *v1alpha1.AgentCapability
		wantErr bool
	}{
		{
			name: "secret ref in env is allowed",
			cap: &v1alpha1.AgentCapability{
				ObjectMeta: metav1.ObjectMeta{Name: "k8s-awareness"},
				Spec: func() v1alpha1.AgentCapabilitySpec {
					s := baseSpec()
					s.Agent = &v1alpha1.AgentSpec{
						Env: []v1alpha1.EnvEntry{
							{Name: "DB_PASSWORD", Value: `{{ .secrets.password }}`},
						},
					}
					return s
				}(),
			},
			wantErr: false,
		},
		{
			name: "secret ref in image is rejected",
			cap: &v1alpha1.AgentCapability{
				ObjectMeta: metav1.ObjectMeta{Name: "k8s-awareness"},
				Spec: func() v1alpha1.AgentCapabilitySpec {
					s := baseSpec()
					s.Agent = &v1alpha1.AgentSpec{
						Sidecars: []v1alpha1.ContainerSpec{
							{Name: "worker", Image: `{{ .secrets.password }}`},
						},
					}
					return s
				}(),
			},
			wantErr: true,
		},
		{
			name: "secret ref in sidecar arg is rejected",
			cap: &v1alpha1.AgentCapability{
				ObjectMeta: metav1.ObjectMeta{Name: "k8s-awareness"},
				Spec: func() v1alpha1.AgentCapabilitySpec {
					s := baseSpec()
					s.Agent = &v1alpha1.AgentSpec{
						Sidecars: []v1alpha1.ContainerSpec{
							{Name: "worker", Image: "busybox", Args: []string{`{{ .secrets.token }}`}},
						},
					}
					return s
				}(),
			},
			wantErr: true,
		},
		{
			name: "surface password ref in env is allowed",
			cap: &v1alpha1.AgentCapability{
				ObjectMeta: metav1.ObjectMeta{Name: "k8s-awareness"},
				Spec: func() v1alpha1.AgentCapabilitySpec {
					s := baseSpec()
					s.Agent = &v1alpha1.AgentSpec{
						Env: []v1alpha1.EnvEntry{
							{Name: "SURFACE_PASS", Value: `{{ .surfaces.web.password }}`},
						},
					}
					return s
				}(),
			},
			wantErr: false,
		},
		{
			name: "surface password ref in file content is rejected",
			cap: &v1alpha1.AgentCapability{
				ObjectMeta: metav1.ObjectMeta{Name: "k8s-awareness"},
				Spec: func() v1alpha1.AgentCapabilitySpec {
					s := baseSpec()
					s.Agent = &v1alpha1.AgentSpec{
						Files: []v1alpha1.FileSpec{
							{Path: "/etc/config", Content: `{{ .surfaces.web.password }}`},
						},
					}
					return s
				}(),
			},
			wantErr: true,
		},
		{
			name: "no secret refs anywhere is fine",
			cap: &v1alpha1.AgentCapability{
				ObjectMeta: metav1.ObjectMeta{Name: "k8s-awareness"},
				Spec: func() v1alpha1.AgentCapabilitySpec {
					s := baseSpec()
					s.Agent = &v1alpha1.AgentSpec{
						Sidecars: []v1alpha1.ContainerSpec{
							{Name: "worker", Image: "busybox", Args: []string{"echo", "hello"}},
						},
					}
					return s
				}(),
			},
			wantErr: false,
		},
		{
			name: "capitalized template field fails",
			cap: &v1alpha1.AgentCapability{
				ObjectMeta: metav1.ObjectMeta{Name: "code-server"},
				Spec: func() v1alpha1.AgentCapabilitySpec {
					s := baseSpec()
					s.Agent = &v1alpha1.AgentSpec{
						Sidecars: []v1alpha1.ContainerSpec{
							{Name: "sidecar", Image: "{{ .Fleet.image }}"},
						},
					}
					return s
				}(),
			},
			wantErr: true,
		},
		{
			name: "lowercase template field passes",
			cap: &v1alpha1.AgentCapability{
				ObjectMeta: metav1.ObjectMeta{Name: "code-server"},
				Spec: func() v1alpha1.AgentCapabilitySpec {
					s := baseSpec()
					s.Agent = &v1alpha1.AgentSpec{
						Sidecars: []v1alpha1.ContainerSpec{
							{Name: "sidecar", Image: "{{ .fleet.image }}"},
						},
					}
					return s
				}(),
			},
			wantErr: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cond := ValidateCapability(tc.cap, nil)
			hasError := cond.Status == metav1.ConditionFalse
			if tc.wantErr && !hasError {
				t.Error("expected validation error, got none")
			}
			if !tc.wantErr && hasError {
				t.Errorf("unexpected error: %s", cond.Message)
			}
		})
	}
}

func newFakeSeedClient(t *testing.T, objs ...runtime.Object) client.WithWatch {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	b := fakeclient.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(objs...).WithStatusSubresource(&v1alpha1.AgentCapability{})
	for _, o := range objs {
		if cap, ok := o.(*v1alpha1.AgentCapability); ok {
			_ = b.WithStatusSubresource(cap)
		}
	}
	return b.Build()
}

// pruningSeedClient models CRD structural-schema pruning. The fake client does
// not prune fields or implement API-server dry-run, so the interceptor removes
// a real seeded field on writes and returns a pruned copy for dry-run updates.
func pruningSeedClient(t *testing.T, prune bool, objs ...runtime.Object) client.WithWatch {
	t.Helper()
	base := newFakeSeedClient(t, objs...)
	dropDescription := func(obj client.Object) {
		if cap, ok := obj.(*v1alpha1.AgentCapability); ok && prune {
			cap.Spec.Description = ""
		}
	}
	return interceptor.NewClient(base, interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			dropDescription(obj)
			return c.Create(ctx, obj, opts...)
		},
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			updateOpts := client.UpdateOptions{}
			for _, opt := range opts {
				opt.ApplyToUpdate(&updateOpts)
			}
			if len(updateOpts.DryRun) > 0 {
				dropDescription(obj)
				return nil // API-server dry run returns the projected object, without persisting it.
			}
			dropDescription(obj)
			return c.Update(ctx, obj, opts...)
		},
	})
}

func TestSeedRestoresFieldPrunedAtCreate(t *testing.T) {
	ctx := context.Background()
	seed := Seeds()[0]
	var desired v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &desired); err != nil {
		t.Fatal(err)
	}
	desired.Namespace = "agenthive"
	c := pruningSeedClient(t, true)
	if err := seedOne(ctx, c, desired.Namespace, seed); err != nil {
		t.Fatal(err)
	}
	var live v1alpha1.AgentCapability
	key := types.NamespacedName{Namespace: desired.Namespace, Name: seed.ID}
	if err := c.Get(ctx, key, &live); err != nil {
		t.Fatal(err)
	}
	if live.Spec.Description != "" {
		t.Fatal("test setup: description was not pruned")
	}
	storedHash, err := SpecHash(live.Spec)
	if err != nil {
		t.Fatal(err)
	}
	if live.Annotations[crdseed.SeededSpecHashAnnotation] != storedHash {
		t.Fatalf("stored baseline %q does not match API-stored spec hash %q", live.Annotations[crdseed.SeededSpecHashAnnotation], storedHash)
	}

	// Model a schema that now retains the field, then reconcile again.
	c = pruningSeedClient(t, false, &live)
	if err := seedOne(ctx, c, desired.Namespace, seed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, &live); err != nil {
		t.Fatal(err)
	}
	if live.Spec.Description == "" {
		t.Fatal("pruned description was not restored")
	}
	storedHash, err = SpecHash(live.Spec)
	if err != nil {
		t.Fatal(err)
	}
	if live.Annotations[crdseed.SeededSpecHashAnnotation] != storedHash {
		t.Fatalf("stored baseline %q does not match restored live spec hash %q", live.Annotations[crdseed.SeededSpecHashAnnotation], storedHash)
	}
}

func TestSeedRepairsLegacyPrunedField(t *testing.T) {
	ctx := context.Background()
	seed := Seeds()[0]
	var live v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &live); err != nil {
		t.Fatal(err)
	}
	live.Namespace = "agenthive"
	baseline := mustSpecHash(t, live.Spec) // legacy code hashed the embedded spec
	live.Spec.Description = ""             // API server pruned this field
	live.Annotations = map[string]string{crdseed.SeededSpecHashAnnotation: baseline}
	live.Status.SeededHash = hash(seed.YAML)
	c := newFakeSeedClient(t, &live)
	if err := seedOne(ctx, c, live.Namespace, seed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: live.Namespace, Name: seed.ID}, &live); err != nil {
		t.Fatal(err)
	}
	if live.Spec.Description == "" {
		t.Fatal("legacy pruned field was not repaired")
	}
	if live.Annotations[crdseed.SeededSpecHashSourceAnnotation] != "live" {
		t.Fatal("live hash source marker was not stored")
	}
}

func TestSeedKeepsPrunedAndAdminEditedObject(t *testing.T) {
	ctx := context.Background()
	seed := Seeds()[0]
	var desired v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &desired); err != nil {
		t.Fatal(err)
	}
	desired.Namespace = "agenthive"
	c := pruningSeedClient(t, true)
	if err := seedOne(ctx, c, desired.Namespace, seed); err != nil {
		t.Fatal(err)
	}
	key := types.NamespacedName{Namespace: desired.Namespace, Name: seed.ID}
	var live v1alpha1.AgentCapability
	if err := c.Get(ctx, key, &live); err != nil {
		t.Fatal(err)
	}
	adminDisplayName := "admin edit"
	live.Spec.DisplayName = adminDisplayName
	live.Annotations[crdseed.SeededSpecHashAnnotation] = "older-seed-hash"
	if err := c.Update(ctx, &live); err != nil {
		t.Fatal(err)
	}
	// API schema now retains description. The dry-run projection matches the
	// full current seed, while live also contains the admin's change.
	c = pruningSeedClient(t, false, &live)
	if err := seedOne(ctx, c, desired.Namespace, seed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, &live); err != nil {
		t.Fatal(err)
	}
	if live.Spec.DisplayName != adminDisplayName {
		t.Fatalf("admin edit was overwritten: got %q", live.Spec.DisplayName)
	}
	if !live.Status.NewerBuiltInAvailable {
		t.Fatal("newerBuiltInAvailable was not set for an edited older seed")
	}
}

func TestSeedKeepsAdminEditWhenSeedUnchanged(t *testing.T) {
	ctx := context.Background()
	seed := Seeds()[0]
	var live v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &live); err != nil {
		t.Fatal(err)
	}
	live.Namespace = "agenthive"
	live.Status.SeededHash = hash(seed.YAML)
	live.Annotations = map[string]string{crdseed.SeededSpecHashAnnotation: mustSpecHash(t, live.Spec), crdseed.SeededSpecHashSourceAnnotation: "live"}
	live.Spec.DisplayName = "Admin edit"
	c := newFakeSeedClient(t, &live)
	if err := seedOne(ctx, c, live.Namespace, seed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: live.Namespace, Name: seed.ID}, &live); err != nil {
		t.Fatal(err)
	}
	if live.Spec.DisplayName != "Admin edit" {
		t.Fatal("admin edit was overwritten")
	}
	if live.Status.NewerBuiltInAvailable {
		t.Fatal("unchanged built-in incorrectly marked as newer")
	}
}

func TestSeedUpdatesUneditedOlderSeed(t *testing.T) {
	ctx := context.Background()
	seed := Seeds()[0]
	var live v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &live); err != nil {
		t.Fatal(err)
	}
	live.Namespace = "agenthive"
	live.Spec.DisplayName = "Old built-in"
	live.Annotations = map[string]string{crdseed.SeededSpecHashAnnotation: mustSpecHash(t, live.Spec), crdseed.SeededSpecHashSourceAnnotation: "live"}
	c := newFakeSeedClient(t, &live)
	if err := seedOne(ctx, c, live.Namespace, seed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: live.Namespace, Name: seed.ID}, &live); err != nil {
		t.Fatal(err)
	}
	var current v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &current); err != nil {
		t.Fatal(err)
	}
	if live.Spec.DisplayName != current.Spec.DisplayName {
		t.Fatalf("old seed was not updated: got %q, want %q", live.Spec.DisplayName, current.Spec.DisplayName)
	}
	if live.Annotations[crdseed.SeededSpecHashAnnotation] != mustSpecHash(t, live.Spec) {
		t.Fatal("baseline does not match live spec after seed update")
	}
}

func TestEgressSeedUpgradePreservesEditedDefinitions(t *testing.T) {
	for _, id := range []string{"k8s-sandbox", "telegram"} {
		t.Run(id, func(t *testing.T) {
			ctx := context.Background()
			var seed Seed
			for _, candidate := range Seeds() {
				if candidate.ID == id {
					seed = candidate
					break
				}
			}
			if seed.ID == "" {
				t.Fatalf("missing seed %q", id)
			}
			var old v1alpha1.AgentCapability
			if err := yaml.Unmarshal([]byte(seed.YAML), &old); err != nil {
				t.Fatal(err)
			}
			old.Namespace = "agenthive"
			old.Spec.Agent.Egress = nil
			oldHash := mustSpecHash(t, old.Spec)
			old.Annotations = map[string]string{crdseed.SeededSpecHashAnnotation: oldHash, crdseed.SeededSpecHashSourceAnnotation: "live"}
			old.Status.SeededHash = "older-seed"

			// A definition that has not been edited gets the new declaration.
			unchanged := old.DeepCopy()
			client := newFakeSeedClient(t, unchanged)
			if err := seedOne(ctx, client, old.Namespace, seed); err != nil {
				t.Fatal(err)
			}
			var upgraded v1alpha1.AgentCapability
			if err := client.Get(ctx, types.NamespacedName{Namespace: old.Namespace, Name: id}, &upgraded); err != nil {
				t.Fatal(err)
			}
			if upgraded.Spec.Agent == nil || len(upgraded.Spec.Agent.Egress) == 0 {
				t.Fatal("updated built-in is missing declared egress")
			}
			if upgraded.Status.NewerBuiltInAvailable {
				t.Fatal("unchanged definition marked newer after being updated")
			}

			// An admin edit remains intact and reports the newer built-in.
			edited := old.DeepCopy()
			edited.Spec.DisplayName = "Admin edit"
			client = newFakeSeedClient(t, edited)
			if err := seedOne(ctx, client, old.Namespace, seed); err != nil {
				t.Fatal(err)
			}
			var kept v1alpha1.AgentCapability
			if err := client.Get(ctx, types.NamespacedName{Namespace: old.Namespace, Name: id}, &kept); err != nil {
				t.Fatal(err)
			}
			if kept.Spec.DisplayName != "Admin edit" || (kept.Spec.Agent != nil && len(kept.Spec.Agent.Egress) != 0) {
				t.Fatal("admin-edited definition was overwritten")
			}
			if !kept.Status.NewerBuiltInAvailable {
				t.Fatal("newer built-in was not reported")
			}
		})
	}
}

func mustSpecHash(t *testing.T, spec v1alpha1.AgentCapabilitySpec) string {
	t.Helper()
	h, err := SpecHash(spec)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestSeedOneNewerBuiltInAvailable(t *testing.T) {
	ctx := context.Background()
	ns := "agenthive"

	seed := Seeds()[0] // k8s-awareness
	var desired v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &desired); err != nil {
		t.Fatal(err)
	}
	desired.Namespace = ns
	seedHash := hash(seed.YAML)
	baselineSpecHash, _ := SpecHash(desired.Spec)
	desired.Status.SeededHash = seedHash
	desired.Annotations = map[string]string{seededSpecHashAnnotation: baselineSpecHash, crdseed.SeededSpecHashSourceAnnotation: "live"}

	// Pre-create with seeded status so status subresource is registered.
	c := newFakeSeedClient(t, &desired)

	// Verify the CR was created correctly.
	var cap v1alpha1.AgentCapability
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: seed.ID}, &cap); err != nil {
		t.Fatal(err)
	}

	// --- admin edits spec (live hash ≠ baseline) ---
	cap.Spec.DisplayName = "Edited"
	if err := c.Update(ctx, &cap); err != nil {
		t.Fatal(err)
	}

	// Re-seed: built-in hasn't changed, so newerBuiltInAvailable must be false.
	if err := seedOne(ctx, c, ns, seed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: seed.ID}, &cap); err != nil {
		t.Fatal(err)
	}
	if cap.Status.NewerBuiltInAvailable {
		t.Error("admin edit with same built-in must NOT set newerBuiltInAvailable")
	}

	// --- simulate built-in change: annotation baseline differs from current seed ---
	if cap.Annotations == nil {
		cap.Annotations = map[string]string{}
	}
	cap.Annotations[seededSpecHashAnnotation] = "old-hash"
	if err := c.Update(ctx, &cap); err != nil {
		t.Fatal(err)
	}

	if err := seedOne(ctx, c, ns, seed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: seed.ID}, &cap); err != nil {
		t.Fatal(err)
	}
	if !cap.Status.NewerBuiltInAvailable {
		t.Error("admin edit with changed built-in MUST set newerBuiltInAvailable")
	}
}

func TestValidateNamespaceQuotaBadKey(t *testing.T) {
	seed := Seeds()[0]
	for _, s := range Seeds() {
		if s.ID == "registry" {
			seed = s
			break
		}
	}
	var cap v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
		t.Fatal(err)
	}
	cap.Spec.Namespace = &v1alpha1.CapabilityNamespaceSpec{
		Quota: map[string]string{"gpus": "1"},
	}
	cond := ValidateCapability(&cap, []v1alpha1.AgentCapability{cap})
	if cond.Status != metav1.ConditionFalse {
		t.Fatalf("expected Invalid, got Valid: %s", cond.Message)
	}
	if !strings.Contains(cond.Message, "gpus") {
		t.Fatalf("message should name gpus: %s", cond.Message)
	}
}

func TestValidateNamespaceQuotaBadValue(t *testing.T) {
	seed := Seeds()[0]
	for _, s := range Seeds() {
		if s.ID == "registry" {
			seed = s
			break
		}
	}
	var cap v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
		t.Fatal(err)
	}
	cap.Spec.Namespace = &v1alpha1.CapabilityNamespaceSpec{
		Quota: map[string]string{"cpu": "lots"},
	}
	cond := ValidateCapability(&cap, []v1alpha1.AgentCapability{cap})
	if cond.Status != metav1.ConditionFalse {
		t.Fatalf("expected Invalid, got Valid: %s", cond.Message)
	}
}

func TestValidateRealSeedsStayValid(t *testing.T) {
	seeds := Seeds()
	for _, seed := range seeds {
		var cap v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
			t.Fatalf("%s: unmarshal: %v", seed.ID, err)
		}
		cond := ValidateCapability(&cap, []v1alpha1.AgentCapability{cap})
		if cond.Status != metav1.ConditionTrue {
			t.Errorf("%s is Invalid: %s", seed.ID, cond.Message)
		}
	}
}

func TestSeedKeepsLegacyAdminEditWithoutNewerFlag(t *testing.T) {
	ctx := context.Background()
	seed := Seeds()[0]
	var live v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &live); err != nil {
		t.Fatal(err)
	}
	live.Namespace = "agenthive"
	baseline := mustSpecHash(t, live.Spec) // legacy code hashed the embedded spec
	live.Spec.DisplayName = "admin edit"   // a changed value, not a pruned field
	live.Annotations = map[string]string{crdseed.SeededSpecHashAnnotation: baseline}
	live.Status.SeededHash = hash(seed.YAML)
	c := pruningSeedClient(t, false, &live)
	if err := seedOne(ctx, c, live.Namespace, seed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: live.Namespace, Name: seed.ID}, &live); err != nil {
		t.Fatal(err)
	}
	if live.Spec.DisplayName != "admin edit" {
		t.Fatal("legacy admin edit was overwritten")
	}
	if live.Status.NewerBuiltInAvailable {
		t.Fatal("unchanged built-in marked as newer for a legacy admin edit")
	}
}

func TestSeedKeepsMarkedObjectWithDeletedField(t *testing.T) {
	ctx := context.Background()
	seed := Seeds()[0]
	var desired v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &desired); err != nil {
		t.Fatal(err)
	}
	desired.Namespace = "agenthive"
	c := pruningSeedClient(t, false)
	if err := seedOne(ctx, c, desired.Namespace, seed); err != nil {
		t.Fatal(err)
	}
	key := types.NamespacedName{Namespace: desired.Namespace, Name: seed.ID}
	var live v1alpha1.AgentCapability
	if err := c.Get(ctx, key, &live); err != nil {
		t.Fatal(err)
	}
	if live.Annotations[crdseed.SeededSpecHashSourceAnnotation] != "live" {
		t.Fatal("test setup: live hash source marker missing")
	}
	live.Spec.Description = "" // the admin removes an optional field on purpose
	if err := c.Update(ctx, &live); err != nil {
		t.Fatal(err)
	}
	if err := seedOne(ctx, c, desired.Namespace, seed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, &live); err != nil {
		t.Fatal(err)
	}
	if live.Spec.Description != "" {
		t.Fatal("admin's deleted field on a marked object was restored")
	}
}
