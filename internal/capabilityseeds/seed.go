package capabilityseeds

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"text/template"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/yaml"
)

const (
	seededSpecHashAnnotation = "agenthive.io/seeded-spec-hash"
	validConditionType       = "Valid"
)

//go:embed seeds/k8s-awareness.yaml
var k8sAwarenessSeed string

//go:embed seeds/k8s-sandbox.yaml
var k8sSandboxSeed string

func Seeds() []Seed {
	return []Seed{
		{ID: "k8s-awareness", YAML: k8sAwarenessSeed},
		{ID: "k8s-sandbox", YAML: k8sSandboxSeed},
	}
}

type Seed struct {
	ID   string
	YAML string
}

func SeedCapabilities(ctx context.Context, c client.Client, namespace string) error {
	for _, seed := range Seeds() {
		if err := seedOne(ctx, c, namespace, seed); err != nil {
			return fmt.Errorf("seeding %s: %w", seed.ID, err)
		}
	}
	return nil
}

func seedOne(ctx context.Context, c client.Client, namespace string, seed Seed) error {
	var desired v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &desired); err != nil {
		return fmt.Errorf("parsing embedded YAML: %w", err)
	}
	desired.Namespace = namespace
	seedHash := hash(seed.YAML)
	baselineSpecHash, err := specHash(desired.Spec)
	if err != nil {
		return fmt.Errorf("hashing embedded spec: %w", err)
	}

	key := types.NamespacedName{Namespace: namespace, Name: seed.ID}
	var existing v1alpha1.AgentCapability
	err = c.Get(ctx, key, &existing)
	if apierrors.IsNotFound(err) {
		desired.Status.SeededHash = seedHash
		desired.Annotations = map[string]string{seededSpecHashAnnotation: baselineSpecHash}
		return c.Create(ctx, &desired)
	}
	if err != nil {
		return err
	}

	// Skip CRs that are being deleted — they will be re-created after
	// the deletion completes on the next startup.
	if !existing.DeletionTimestamp.IsZero() {
		return nil
	}

	liveSpecHash, err := specHash(existing.Spec)
	if err != nil {
		return fmt.Errorf("hashing existing spec: %w", err)
	}
	baseline := existing.Annotations[seededSpecHashAnnotation]
	if baseline == "" && existing.Status.SeededHash == seedHash {
		baseline = baselineSpecHash
	}
	if baseline != "" && liveSpecHash == baseline {
		existing.Spec = desired.Spec
		existing.Status.SeededHash = seedHash
		existing.Status.BuiltInGeneration++
		if existing.Annotations == nil {
			existing.Annotations = map[string]string{}
		}
		existing.Annotations[seededSpecHashAnnotation] = baselineSpecHash
		existing.Status.NewerBuiltInAvailable = false
		return c.Update(ctx, &existing)
	}

	if !existing.Status.NewerBuiltInAvailable {
		existing.Status.NewerBuiltInAvailable = true
		return c.Status().Update(ctx, &existing)
	}
	return nil
}

func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func specHash(spec v1alpha1.AgentCapabilitySpec) (string, error) {
	data, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	return hash(string(data)), nil
}

func SeedHash(name string) string {
	for _, seed := range Seeds() {
		if seed.ID == name {
			return hash(seed.YAML)
		}
	}
	return ""
}

func IsSeed(name string) bool {
	for _, seed := range Seeds() {
		if seed.ID == name {
			return true
		}
	}
	return false
}

// HarnessSkillOverrideMigrator migrates a saved Harness skill override into
// the AgentCapability CR's spec.skill.content and removes the override from
// the settings store. Call once after SeedCapabilities.
type HarnessSkillOverrideMigrator interface {
	// GetHarnessSkillOverride returns the saved override content for the
	// given skill name, or ("", false) if there is none.
	GetHarnessSkillOverride(context.Context, string) (string, bool)
	// RemoveHarnessSkillOverride removes the saved override for the given
	// skill name from the settings store.
	RemoveHarnessSkillOverride(context.Context, string) error
}

// MigrateHarnessSkillOverrides iterates seeded capabilities that have a
// skill, checks for a saved Harness override, and if found, copies the
// override content into the CR's spec.skill.content (marking it as edited
// so future built-in upgrades preserve it), then removes the override.
func MigrateHarnessSkillOverrides(ctx context.Context, c client.Client, namespace string, migrator HarnessSkillOverrideMigrator) error {
	for _, seed := range Seeds() {
		var cap v1alpha1.AgentCapability
		_ = yaml.Unmarshal([]byte(seed.YAML), &cap)
		if cap.Spec.Skill == nil {
			continue
		}
		skillName := cap.Spec.Skill.Name
		override, ok := migrator.GetHarnessSkillOverride(ctx, skillName)
		if !ok || override == "" {
			continue
		}
		// Read the live CR.
		key := types.NamespacedName{Namespace: namespace, Name: seed.ID}
		var live v1alpha1.AgentCapability
		if err := c.Get(ctx, key, &live); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return fmt.Errorf("getting %s for harness migration: %w", seed.ID, err)
		}
		// Copy override into spec.skill.content and mark as edited.
		if live.Spec.Skill == nil {
			live.Spec.Skill = &v1alpha1.SkillSpec{Name: skillName}
		}
		live.Spec.Skill.Content = override
		if live.Annotations == nil {
			live.Annotations = map[string]string{}
		}
		live.Annotations[seededSpecHashAnnotation] = ""
		if err := c.Update(ctx, &live); err != nil {
			return fmt.Errorf("updating %s with harness override: %w", seed.ID, err)
		}
		if err := migrator.RemoveHarnessSkillOverride(ctx, skillName); err != nil {
			return fmt.Errorf("removing harness override for %s: %w", skillName, err)
		}
	}
	return nil
}

type Validator struct {
	client.Client
}

func (v *Validator) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	var cap v1alpha1.AgentCapability
	if err := v.Get(ctx, req.NamespacedName, &cap); err != nil {
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}
	var all v1alpha1.AgentCapabilityList
	if err := v.List(ctx, &all, client.InNamespace(cap.Namespace)); err != nil {
		return reconcile.Result{}, err
	}
	condition := ValidateCapability(&cap, all.Items)
	condition.ObservedGeneration = cap.Generation
	if previous := apiMeta.FindStatusCondition(cap.Status.Conditions, validConditionType); previous != nil && previous.Status == condition.Status && previous.Reason == condition.Reason && previous.Message == condition.Message && previous.ObservedGeneration == condition.ObservedGeneration {
		return reconcile.Result{}, nil
	}
	apiMeta.SetStatusCondition(&cap.Status.Conditions, condition)
	return reconcile.Result{}, v.Status().Update(ctx, &cap)
}

func SetupValidator(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.AgentCapability{}, builder.WithPredicates(predicate.Funcs{
			CreateFunc:  func(event.CreateEvent) bool { return true },
			UpdateFunc:  func(e event.UpdateEvent) bool { return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() },
			DeleteFunc:  func(event.DeleteEvent) bool { return false },
			GenericFunc: func(event.GenericEvent) bool { return false },
		})).
		Complete(&Validator{Client: mgr.GetClient()})
}

// ValidateCapability validates the given AgentCapability against schema
// rules and returns a Valid condition. Exported for the admin API.
func ValidateCapability(cap *v1alpha1.AgentCapability, all []v1alpha1.AgentCapability) metav1.Condition {
	condition := metav1.Condition{Type: validConditionType, Status: metav1.ConditionTrue, Reason: "Valid", Message: "Capability definition is valid"}
	if !IsSeed(cap.Name) {
		condition.Status = metav1.ConditionFalse
		condition.Reason = "CustomCapabilitiesNotEnabled"
		condition.Message = "custom capabilities are not enabled"
		return condition
	}

	errs := validateSpec(cap.Spec)
	shortNames := map[string]string{}
	for _, other := range all {
		if other.Name != cap.Name && other.Spec.ShortName != "" {
			shortNames[other.Spec.ShortName] = other.Name
		}
	}
	if cap.Spec.ShortName != "" {
		if names := validation.IsDNS1123Label(cap.Spec.ShortName); len(names) > 0 {
			errs = append(errs, "shortName must be a DNS label: "+strings.Join(names, ", "))
		}
		if len(cap.Spec.ShortName) > 20 {
			errs = append(errs, "shortName must be at most 20 characters")
		}
		if cap.Spec.ShortName == "build" {
			errs = append(errs, "shortName \"build\" is reserved")
		}
		if other, ok := shortNames[cap.Spec.ShortName]; ok {
			errs = append(errs, fmt.Sprintf("shortName %q is already used by %s", cap.Spec.ShortName, other))
		}
	}
	if len(errs) == 0 {
		return condition
	}
	condition.Status = metav1.ConditionFalse
	condition.Reason = "SchemaInvalid"
	condition.Message = strings.Join(errs, "; ")
	return condition
}

func validateSpec(spec v1alpha1.AgentCapabilitySpec) []string {
	var errs []string
	if len(spec.Secrets) > 0 {
		errs = append(errs, "secrets are not supported yet")
	}
	if strings.TrimSpace(spec.DisplayName) == "" {
		errs = append(errs, "displayName is required")
	}
	if strings.TrimSpace(spec.Category) == "" {
		errs = append(errs, "category is required")
	}
	if strings.TrimSpace(spec.Summary) == "" {
		errs = append(errs, "summary is required")
	}
	if spec.ShortName == "build" {
		errs = append(errs, "shortName \"build\" is reserved")
	}
	checkSettings := func(label string, settings []v1alpha1.SettingSpec) {
		seen := map[string]bool{}
		for _, setting := range settings {
			if setting.Key == "" {
				errs = append(errs, label+" setting key is required")
			} else if seen[setting.Key] {
				errs = append(errs, fmt.Sprintf("duplicate %s setting key: %s", label, setting.Key))
			}
			seen[setting.Key] = true
			if !knownSettingType(setting.Type) {
				errs = append(errs, fmt.Sprintf("unknown %s setting type: %s", label, setting.Type))
			}
		}
	}
	checkSettings("instance", spec.Settings)
	checkSettings("fleet", spec.FleetSettings)
	if spec.Agent == nil {
		return errs
	}
	unique := func(label string, names []string) {
		seen := map[string]bool{}
		for _, name := range names {
			if seen[name] {
				errs = append(errs, fmt.Sprintf("duplicate %s name: %s", label, name))
			}
			seen[name] = true
		}
	}
	var sidecars, volumes, surfaces []string
	for _, sidecar := range spec.Agent.Sidecars {
		sidecars = append(sidecars, sidecar.Name)
	}
	for _, volume := range spec.Agent.Volumes {
		volumes = append(volumes, volume.Name)
	}
	for _, surface := range spec.Agent.Surfaces {
		surfaces = append(surfaces, surface.Key)
	}
	unique("sidecar", sidecars)
	unique("volume", volumes)
	unique("surface", surfaces)
	validateAgentTemplates(spec.Agent, &errs)
	return errs
}

func knownSettingType(kind string) bool {
	switch kind {
	case "string", "bool", "int", "enum", "image", "resources", "surface", "quantity", "credentialRefs", "quota":
		return true
	default:
		return false
	}
}

func validateAgentTemplates(agent *v1alpha1.AgentSpec, errs *[]string) {
	parse := func(path, value string) {
		if _, err := template.New(path).Funcs(template.FuncMap{
			"quote": func(value string) string { return value },
			"default": func(fallback, value any) any {
				if value == nil || value == "" {
					return fallback
				}
				return value
			},
			"b64enc": func(value string) string { return value },
			"toYaml": func(value any) string { return fmt.Sprint(value) },
			"trunc":  func(_ int, value string) string { return value },
			"lower":  strings.ToLower,
			"upper":  strings.ToUpper,
		}).Parse(value); err != nil {
			*errs = append(*errs, fmt.Sprintf("%s: %v", path, err))
		}
	}
	for i, env := range agent.Env {
		parse(fmt.Sprintf("agent.env[%d].value", i), env.Value)
	}
	for i, sidecar := range agent.Sidecars {
		parse(fmt.Sprintf("agent.sidecars[%d].image", i), sidecar.Image)
		for j, env := range sidecar.Env {
			parse(fmt.Sprintf("agent.sidecars[%d].env[%d].value", i, j), env.Value)
		}
	}
	for i, file := range agent.Files {
		parse(fmt.Sprintf("agent.files[%d].content", i), file.Content)
	}
}
